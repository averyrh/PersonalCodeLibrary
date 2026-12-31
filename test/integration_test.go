package test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avery/personal-code-library/internal/cli"
	"github.com/avery/personal-code-library/internal/model"
)

func runCLI(t *testing.T, home string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	fullArgs := append([]string{"--home", home}, args...)
	code := cli.Run(context.Background(), fullArgs, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestEndToEndLifecycle(t *testing.T) {
	home := t.TempDir()
	libRoot := filepath.Join(t.TempDir(), "pcl-lib")
	libMod := "pcl.local/e2e"
	t.Cleanup(func() {
		// Git marks object files read-only on Windows; clear write bit so TempDir cleanup succeeds.
		_ = filepath.WalkDir(libRoot, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			_ = os.Chmod(p, 0o666)
			return nil
		})
	})

	// 1. init --with-examples -> list --compact -> search -> show --api --json
	code, out, errOut := runCLI(t, home, "init", libRoot, "--module", libMod, "--with-examples", "--json")
	if code != 0 {
		t.Fatalf("init failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	var initResp struct {
		TotalEntries int `json:"total_entries"`
	}
	if err := json.Unmarshal([]byte(out), &initResp); err != nil {
		t.Fatalf("parse init json: %v\n%s", err, out)
	}
	if initResp.TotalEntries < 2 {
		t.Fatalf("expected >= 2 seed entries, got %d", initResp.TotalEntries)
	}

	// Enable auto_commit so promote/update create git commits when git is available.
	code, out, errOut = runCLI(t, home, "config", "set", "auto_commit", "true")
	if code != 0 {
		t.Fatalf("config set auto_commit failed (%d): %s %s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, home, "list", "--compact")
	if code != 0 || !strings.Contains(out, "resilience/retry") || !strings.Contains(out, "slicesx/chunk") {
		t.Fatalf("list --compact failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, home, "search", "retry backoff", "--json")
	if code != 0 {
		t.Fatalf("search failed (%d): %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "resilience/retry") {
		t.Fatalf("expected resilience/retry in search results, got: %s", out)
	}

	code, out, errOut = runCLI(t, home, "show", "resilience/retry", "--api", "--json")
	if code != 0 {
		t.Fatalf("show --api --json failed (%d): %s %s", code, out, errOut)
	}
	var showResp struct {
		ID      string        `json:"id"`
		Version string        `json:"version"`
		Go      *model.GoMeta `json:"go"`
	}
	if err := json.Unmarshal([]byte(out), &showResp); err != nil {
		t.Fatalf("parse show json: %v\n%s", err, out)
	}
	if showResp.ID != "resilience/retry" || showResp.Go == nil || len(showResp.Go.ExportedSymbols) == 0 {
		t.Fatalf("unexpected show payload: %+v", showResp)
	}

	// 2. Defective candidate -> validate exit 2 -> fix with intra-library dep -> stage -> _drafts isolation -> promote
	badDir := filepath.Join(t.TempDir(), "badpkg")
	writeTestFile(t, badDir, "bad.go", `package badpkg

import "example.com/foo/internal/secret"

func NoDoc(x int) int {
	_ = secret.Val
	// TODO remove this
	if x == 1 {
		return 1
	} else if x == 2 {
		return 2
	} else if x == 3 {
		return 3
	} else if x == 4 {
		return 4
	} else if x == 5 {
		return 5
	} else if x == 6 {
		return 6
	} else if x == 7 {
		return 7
	} else if x == 8 {
		return 8
	} else if x == 9 {
		return 9
	} else if x == 10 {
		return 10
	} else if x == 11 {
		return 11
	} else if x == 12 {
		return 12
	} else if x == 13 {
		return 13
	} else if x == 14 {
		return 14
	} else if x == 15 {
		return 15
	}
	return 0
}
`)
	code, out, errOut = runCLI(t, home, "validate", badDir, "--skip-tests", "--json")
	if code != 2 {
		t.Fatalf("expected validate exit code 2 for defective candidate, got %d: stdout=%s stderr=%s", code, out, errOut)
	}
	var badReport model.QualityReport
	if err := json.Unmarshal([]byte(out), &badReport); err != nil {
		t.Fatalf("parse bad validate report: %v\n%s", err, out)
	}
	if badReport.Passed {
		t.Fatal("expected badReport.Passed == false")
	}
	errRules := make(map[string]bool)
	for _, f := range badReport.Errors {
		errRules[f.Rule] = true
	}
	for _, expected := range []string{"package-doc", "godoc-missing", "todo-comment", "coupled-import", "cyclomatic"} {
		if !errRules[expected] {
			t.Errorf("expected error rule %q in validate output, got %+v", expected, badReport.Errors)
		}
	}

	// Fixed candidate importing <libMod>/pkg/resilience/retry (transitive intra-library dep).
	goodDir := filepath.Join(t.TempDir(), "fetch")
	writeTestFile(t, goodDir, "fetch.go", `// Package fetch wraps retry logic for string-returning operations.
package fetch

import (
	"context"
	"time"

	"`+libMod+`/pkg/resilience/retry"
)

// WithRetry executes fn using exponential backoff.
func WithRetry(ctx context.Context, attempts int, fn func(context.Context) (string, error)) (string, error) {
	return retry.Do(ctx, retry.Config{
		MaxAttempts:  attempts,
		InitialDelay: time.Millisecond,
		MaxDelay:     5 * time.Millisecond,
		Sleep: func(context.Context, time.Duration) error {
			return nil
		},
	}, fn)
}
`)
	writeTestFile(t, goodDir, "fetch_test.go", `package fetch

import (
	"context"
	"errors"
	"testing"
)

func TestWithRetry(t *testing.T) {
	calls := 0
	got, err := WithRetry(context.Background(), 3, func(context.Context) (string, error) {
		calls++
		if calls < 2 {
			return "", errors.New("transient")
		}
		return "ok", nil
	})
	if err != nil {
		t.Fatalf("WithRetry failed: %v", err)
	}
	if got != "ok" || calls != 2 {
		t.Fatalf("got (%q, %d), want (\"ok\", 2)", got, calls)
	}
}
`)

	code, out, errOut = runCLI(t, home, "validate", goodDir, "--category", "net", "--json")
	if code != 0 {
		t.Fatalf("expected validate pass (0), got %d: stdout=%s stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, home, "stage", goodDir,
		"--category", "net",
		"--name", "fetch",
		"--title", "Retry Fetch Wrapper",
		"--summary", "Executes string operations with retry backoff.",
		"--tags", "net,retry,wrapper",
		"--origin", "e2e-test")
	if code != 0 {
		t.Fatalf("stage failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	// Verify _drafts/ does not break `go test ./...` inside the library root.
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = libRoot
	if testOut, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test ./... in library root failed while draft staged: %v\n%s", err, string(testOut))
	}

	code, out, errOut = runCLI(t, home, "promote", "net/fetch", "--json")
	if code != 0 {
		t.Fatalf("promote failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	for _, rel := range []string{"index.json", "CATALOG.md", filepath.Join("pkg", "net", "fetch", "README.md")} {
		p := filepath.Join(libRoot, rel)
		info, err := os.Stat(p)
		if err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty %s after promote, err=%v", rel, err)
		}
	}

	if _, err := exec.LookPath("git"); err == nil {
		logCmd := exec.Command("git", "log", "--oneline", "-n", "5")
		logCmd.Dir = libRoot
		logOut, err := logCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git log failed: %v\n%s", err, string(logOut))
		}
		if !strings.Contains(string(logOut), "net/fetch") {
			t.Fatalf("expected git commit for net/fetch, got:\n%s", string(logOut))
		}
	}

	// 3. Vendor net/fetch (with transitive resilience/retry) into a fresh consumer module.
	consumerDir := filepath.Join(t.TempDir(), "consumer")
	writeTestFile(t, consumerDir, "go.mod", "module example.com/consumer\n\ngo 1.24\n")

	code, out, errOut = runCLI(t, home, "vendor", "net/fetch",
		"--into", filepath.Join(consumerDir, "internal", "vendorlib"),
		"--project", consumerDir,
		"--json")
	if code != 0 {
		t.Fatalf("vendor failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	// Check provenance header + rewritten import in vendored fetch.go.
	vendoredFetchPath := filepath.Join(consumerDir, "internal", "vendorlib", "fetch", "fetch.go")
	vendoredBytes, err := os.ReadFile(vendoredFetchPath)
	if err != nil {
		t.Fatalf("read vendored fetch.go: %v", err)
	}
	vendoredSrc := string(vendoredBytes)
	if !strings.Contains(vendoredSrc, "pcl:vendored") && !strings.Contains(vendoredSrc, "net/fetch") {
		t.Fatalf("expected provenance header in vendored fetch.go, got:\n%s", vendoredSrc)
	}
	if strings.Contains(vendoredSrc, libMod+"/pkg/resilience/retry") {
		t.Fatalf("expected import path to be rewritten away from %s, got:\n%s", libMod, vendoredSrc)
	}
	if !strings.Contains(vendoredSrc, "example.com/consumer/internal/vendorlib/retry") {
		t.Fatalf("expected rewritten import to example.com/consumer/internal/vendorlib/retry, got:\n%s", vendoredSrc)
	}

	manifestPath := filepath.Join(consumerDir, ".pcl-manifest.json")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected .pcl-manifest.json at %s: %v", manifestPath, err)
	}

	// Add a consumer test that imports the vendored package and run `go test ./...`.
	writeTestFile(t, consumerDir, "consumer_test.go", `package consumer

import (
	"context"
	"testing"

	"example.com/consumer/internal/vendorlib/fetch"
)

func TestConsumerUsesVendoredFetch(t *testing.T) {
	got, err := fetch.WithRetry(context.Background(), 2, func(context.Context) (string, error) {
		return "done", nil
	})
	if err != nil || got != "done" {
		t.Fatalf("WithRetry = (%q, %v), want (\"done\", nil)", got, err)
	}
}
`)
	consumerTest := exec.Command("go", "test", "./...")
	consumerTest.Dir = consumerDir
	if testOut, err := consumerTest.CombinedOutput(); err != nil {
		t.Fatalf("go test ./... in consumer module failed: %v\n%s", err, string(testOut))
	}

	// 4. Update library package: additive (minor) then breaking (major), diff & sync (clean + force).
	v2Additive := filepath.Join(t.TempDir(), "fetch-v2")
	writeTestFile(t, v2Additive, "fetch.go", `// Package fetch wraps retry logic for string-returning operations.
package fetch

import (
	"context"
	"time"

	"`+libMod+`/pkg/resilience/retry"
)

// WithRetry executes fn using exponential backoff.
func WithRetry(ctx context.Context, attempts int, fn func(context.Context) (string, error)) (string, error) {
	return retry.Do(ctx, retry.Config{
		MaxAttempts:  attempts,
		InitialDelay: time.Millisecond,
		MaxDelay:     5 * time.Millisecond,
		Sleep: func(context.Context, time.Duration) error {
			return nil
		},
	}, fn)
}

// Once runs fn with a single attempt.
func Once(ctx context.Context, fn func(context.Context) (string, error)) (string, error) {
	return WithRetry(ctx, 1, fn)
}
`)
	writeTestFile(t, v2Additive, "fetch_test.go", `package fetch

import (
	"context"
	"errors"
	"testing"
)

func TestOnce(t *testing.T) {
	got, err := Once(context.Background(), func(context.Context) (string, error) { return "single", nil })
	if err != nil || got != "single" {
		t.Fatalf("Once = (%q, %v)", got, err)
	}
	calls := 0
	got, err = WithRetry(context.Background(), 2, func(context.Context) (string, error) {
		calls++
		if calls < 2 {
			return "", errors.New("retry")
		}
		return "ok", nil
	})
	if err != nil || got != "ok" {
		t.Fatalf("WithRetry = (%q, %v)", got, err)
	}
}
`)
	code, out, errOut = runCLI(t, home, "update", "net/fetch", v2Additive, "--bump", "auto", "--json")
	if code != 0 {
		t.Fatalf("additive update failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	var updMinor struct {
		NewVersion string `json:"new_version"`
		Bump       string `json:"bump"`
	}
	if err := json.Unmarshal([]byte(out), &updMinor); err != nil {
		t.Fatalf("parse minor update json: %v\n%s", err, out)
	}
	if updMinor.Bump != "minor" || updMinor.NewVersion != "1.1.0" {
		t.Fatalf("expected minor bump to 1.1.0, got %+v", updMinor)
	}

	// diff should report update available.
	code, out, errOut = runCLI(t, home, "diff", "--project", consumerDir, "--json")
	if code != 0 {
		t.Fatalf("diff failed (%d): %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "net/fetch") {
		t.Fatalf("expected net/fetch in diff output, got: %s", out)
	}

	// Clean sync should update to 1.1.0.
	code, out, errOut = runCLI(t, home, "sync", "net/fetch", "--project", consumerDir, "--json")
	if code != 0 {
		t.Fatalf("clean sync failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	syncedBytes, err := os.ReadFile(vendoredFetchPath)
	if err != nil {
		t.Fatalf("read synced fetch.go: %v", err)
	}
	if !strings.Contains(string(syncedBytes), "func Once(") {
		t.Fatalf("expected synced fetch.go to contain func Once, got:\n%s", string(syncedBytes))
	}

	// Breaking update -> auto bumps to 2.0.0 (major).
	v3Breaking := filepath.Join(t.TempDir(), "fetch-v3")
	writeTestFile(t, v3Breaking, "fetch.go", `// Package fetch wraps retry logic for string-returning operations.
package fetch

import (
	"context"
	"time"

	"`+libMod+`/pkg/resilience/retry"
)

// WithRetry executes fn using exponential backoff and returns attempts used.
func WithRetry(ctx context.Context, attempts int, fn func(context.Context) (string, error)) (string, int, error) {
	calls := 0
	val, err := retry.Do(ctx, retry.Config{
		MaxAttempts:  attempts,
		InitialDelay: time.Millisecond,
		MaxDelay:     5 * time.Millisecond,
		Sleep: func(context.Context, time.Duration) error {
			return nil
		},
	}, func(c context.Context) (string, error) {
		calls++
		return fn(c)
	})
	return val, calls, err
}
`)
	writeTestFile(t, v3Breaking, "fetch_test.go", `package fetch

import (
	"context"
	"errors"
	"testing"
)

func TestWithRetryV3(t *testing.T) {
	got, calls, err := WithRetry(context.Background(), 2, func(context.Context) (string, error) {
		if callsCount := false; callsCount {
			return "", nil
		}
		return "v3", nil
	})
	if err != nil || got != "v3" || calls != 1 {
		t.Fatalf("WithRetry v3 = (%q, %d, %v)", got, calls, err)
	}
	attempts := 0
	got, calls, err = WithRetry(context.Background(), 3, func(context.Context) (string, error) {
		attempts++
		if attempts < 2 {
			return "", errors.New("retry")
		}
		return "v3-retry", nil
	})
	if err != nil || got != "v3-retry" || calls != 2 {
		t.Fatalf("WithRetry v3 retry = (%q, %d, %v)", got, calls, err)
	}
}
`)
	code, out, errOut = runCLI(t, home, "update", "net/fetch", v3Breaking, "--bump", "auto", "--json")
	if code != 0 {
		t.Fatalf("breaking update failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	var updMajor struct {
		NewVersion string `json:"new_version"`
		Bump       string `json:"bump"`
	}
	if err := json.Unmarshal([]byte(out), &updMajor); err != nil {
		t.Fatalf("parse major update json: %v\n%s", err, out)
	}
	if updMajor.Bump != "major" || updMajor.NewVersion != "2.0.0" {
		t.Fatalf("expected major bump to 2.0.0, got %+v", updMajor)
	}

	// Simulate local edit in consumer -> sync without --force must refuse to overwrite.
	edited := string(syncedBytes) + "\n// local modification\n"
	if err := os.WriteFile(vendoredFetchPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, home, "sync", "net/fetch", "--project", consumerDir, "--json")
	if code == 0 && strings.Contains(out, "func WithRetry(ctx context.Context, attempts int, fn func(context.Context) (string, error)) (string, int, error)") {
		t.Fatalf("sync without --force should not overwrite locally modified file: %s", out)
	}
	stillEdited, _ := os.ReadFile(vendoredFetchPath)
	if !strings.Contains(string(stillEdited), "// local modification") {
		t.Fatalf("expected local modification to be preserved without --force, got:\n%s", string(stillEdited))
	}

	// sync --force must overwrite.
	code, out, errOut = runCLI(t, home, "sync", "net/fetch", "--project", consumerDir, "--force", "--json")
	if code != 0 {
		t.Fatalf("sync --force failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	forcedBytes, _ := os.ReadFile(vendoredFetchPath)
	if strings.Contains(string(forcedBytes), "// local modification") || !strings.Contains(string(forcedBytes), "(string, int, error)") {
		t.Fatalf("expected sync --force to overwrite with v2.0.0, got:\n%s", string(forcedBytes))
	}

	// 5. install-skill --target <t.TempDir()>
	skillTarget := filepath.Join(t.TempDir(), "skill-out")
	code, out, errOut = runCLI(t, home, "install-skill", "--target", skillTarget)
	if code != 0 {
		t.Fatalf("install-skill failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	skillMDBytes, err := os.ReadFile(filepath.Join(skillTarget, "SKILL.md"))
	if err != nil {
		t.Fatalf("read installed SKILL.md: %v", err)
	}
	skillMD := string(skillMDBytes)
	if !strings.Contains(skillMD, "name: personal-code-library") {
		t.Fatalf("installed SKILL.md missing expected frontmatter:\n%s", skillMD)
	}
	refsDir := filepath.Join(skillTarget, "references")
	refs, err := os.ReadDir(refsDir)
	if err != nil || len(refs) == 0 {
		t.Fatalf("expected non-empty references/ directory, err=%v count=%d", err, len(refs))
	}
	for _, ref := range refs {
		if ref.IsDir() {
			continue
		}
		info, err := ref.Info()
		if err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty reference file %s", ref.Name())
		}
	}

	// 6. Non-Go generic language entry (python) through stage -> promote -> search -> vendor.
	pyDir := filepath.Join(t.TempDir(), "slugify")
	writeTestFile(t, pyDir, "slugify.py", "def slugify(text: str) -> str:\n    return '-'.join(text.lower().split())\n")
	writeTestFile(t, pyDir, "README.md", "# slugify\n\nSimple URL slug helper.\n")

	code, out, errOut = runCLI(t, home, "stage", pyDir,
		"--lang", "python",
		"--category", "text",
		"--name", "slugify",
		"--title", "Python Slugify",
		"--summary", "Converts text into lowercase hyphenated slugs.",
		"--tags", "python,text,slug")
	if code != 0 {
		t.Fatalf("python stage failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, home, "promote", "text/slugify", "--lang", "python")
	if code != 0 {
		t.Fatalf("python promote failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, home, "search", "slugify", "--lang", "python", "--json")
	if code != 0 || !strings.Contains(out, "text/slugify") {
		t.Fatalf("python search failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}

	pyVendorDir := filepath.Join(consumerDir, "scripts", "slugify")
	code, out, errOut = runCLI(t, home, "vendor", "text/slugify",
		"--lang", "python",
		"--into", pyVendorDir,
		"--project", consumerDir)
	if code != 0 {
		t.Fatalf("python vendor failed (%d): stdout=%s stderr=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(pyVendorDir, "slugify.py")); err != nil {
		t.Fatalf("expected vendored slugify.py: %v", err)
	}
}
