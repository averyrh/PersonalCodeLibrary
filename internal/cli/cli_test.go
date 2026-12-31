package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestCLIInitListSearchShowAndVendor(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	// Init with seed examples
	code, out, errOut := runCLI(t, "--home", home, "init", "--with-examples", "--no-git", "--json")
	if code != 0 {
		t.Fatalf("init failed (code %d): stdout=%s stderr=%s", code, out, errOut)
	}
	var initRes map[string]any
	if err := json.Unmarshal([]byte(out), &initRes); err != nil {
		t.Fatalf("parse init json: %v\n%s", err, out)
	}
	if int(initRes["total_entries"].(float64)) < 2 {
		t.Fatalf("expected >=2 seed entries, got %v", initRes)
	}

	// List compact
	code, out, errOut = runCLI(t, "list", "--compact", "--home", home)
	if code != 0 {
		t.Fatalf("list failed (code %d): %s", code, errOut)
	}
	if !strings.Contains(out, "resilience/retry") || !strings.Contains(out, "slicesx/chunk") {
		t.Fatalf("list compact missing seeds:\n%s", out)
	}

	// Search with flag AFTER positional arg
	code, out, errOut = runCLI(t, "search", "exponential backoff retry", "--home", home, "--json")
	if code != 0 {
		t.Fatalf("search failed (code %d): %s", code, errOut)
	}
	if !strings.Contains(out, "resilience/retry") {
		t.Fatalf("search missing resilience/retry:\n%s", out)
	}

	// Show defaults to --api
	code, out, errOut = runCLI(t, "--home", home, "show", "slicesx/chunk")
	if code != 0 {
		t.Fatalf("show failed (code %d): %s", code, errOut)
	}
	if !strings.Contains(out, "Exported API:") || !strings.Contains(out, "Chunk") {
		t.Fatalf("show --api output unexpected:\n%s", out)
	}

	// Import hint
	code, out, errOut = runCLI(t, "--home", home, "import-hint", "slicesx/chunk")
	if code != 0 {
		t.Fatalf("import-hint failed (code %d): %s", code, errOut)
	}
	if !strings.Contains(out, "replace pcl.local/library =>") {
		t.Fatalf("import-hint unexpected:\n%s", out)
	}

	// Vendor
	into := filepath.Join(proj, "internal", "chunk")
	code, out, errOut = runCLI(t, "--home", home, "vendor", "slicesx/chunk", "--into", into, "--project", proj, "--with-tests")
	if code != 0 {
		t.Fatalf("vendor failed (code %d): stdout=%s stderr=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(into, "chunk.go")); err != nil {
		t.Fatalf("expected vendored chunk.go: %v", err)
	}

	// Diff
	code, out, errOut = runCLI(t, "--home", home, "diff", "--project", proj)
	if code != 0 {
		t.Fatalf("diff failed (code %d): %s", code, errOut)
	}
	if !strings.Contains(out, "up-to-date") {
		t.Fatalf("expected up-to-date diff:\n%s", out)
	}

	// Config set/get
	code, _, errOut = runCLI(t, "--home", home, "config", "set", "policy.min_coverage_pct", "85")
	if code != 0 {
		t.Fatalf("config set failed: %s", errOut)
	}
	code, out, errOut = runCLI(t, "--home", home, "config", "get", "policy.min_coverage_pct")
	if code != 0 || strings.TrimSpace(out) != "85" {
		t.Fatalf("config get failed (code %d): out=%q err=%s", code, out, errOut)
	}
}

func TestCLIValidateFailureExitCodeAndJSONError(t *testing.T) {
	home := t.TempDir()
	badPkg := t.TempDir()
	if err := os.WriteFile(filepath.Join(badPkg, "bad.go"), []byte("package bad\nfunc Boom() { panic(\"oops\") }\n"), 0o644); err != nil {
		t.Fatalf("write bad.go: %v", err)
	}

	code, out, _ := runCLI(t, "--home", home, "validate", badPkg, "--skip-tests", "--json")
	if code != exitValidationFailed {
		t.Fatalf("expected exit code 2, got %d (out=%s)", code, out)
	}

	// Unknown command emits JSON error envelope when --json is set
	code, out, _ = runCLI(t, "--json", "not-a-command")
	if code != exitErr {
		t.Fatalf("expected exit code 1, got %d", code)
	}
	var errEnv map[string]string
	if err := json.Unmarshal([]byte(out), &errEnv); err != nil || errEnv["error"] == "" {
		t.Fatalf("expected JSON error envelope, got %q", out)
	}
}

func TestCLIInstallSkillIntoTempTarget(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(t.TempDir(), "personal-code-library")

	code, out, errOut := runCLI(t, "--home", home, "install-skill", "--target", target)
	if code != 0 {
		t.Fatalf("install-skill failed (code %d): %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(target, "SKILL.md")); err != nil {
		t.Fatalf("expected SKILL.md in %s: %v (out=%s)", target, err, out)
	}
	if _, err := os.Stat(filepath.Join(target, "references", "quality-standards.md")); err != nil {
		t.Fatalf("expected references/quality-standards.md in %s: %v", target, err)
	}

	// Re-running without --force fails cleanly
	code, _, _ = runCLI(t, "--home", home, "install-skill", "--target", target)
	if code != exitErr {
		t.Fatalf("expected error without --force, got exit code %d", code)
	}

	// Re-running with --force succeeds
	code, _, errOut = runCLI(t, "--home", home, "install-skill", "--target", target, "--force")
	if code != 0 {
		t.Fatalf("install-skill --force failed: %s", errOut)
	}
}
