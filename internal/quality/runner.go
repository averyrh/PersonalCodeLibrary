package quality

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
)

type runnerResult struct {
	vetClean    bool
	testsPassed bool
	raceChecked bool
	coveragePct float64
	errors      []model.QualityFinding
	warnings    []model.QualityFinding
	info        []string
}

func runIsolatedChecks(ctx context.Context, opts ValidateOptions, pkgInfo *golang.PackageInfo) (*runnerResult, error) {
	res := &runnerResult{}

	tmpDir, err := os.MkdirTemp("", "pcl-validate-*")
	if err != nil {
		return nil, fmt.Errorf("create temp validation dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	var targetDir string
	if opts.Category != "" && opts.Name != "" {
		targetDir = filepath.Join(tmpDir, "pkg", filepath.FromSlash(opts.Category), filepath.FromSlash(opts.Name))
	} else {
		targetDir = filepath.Join(tmpDir, "candidate")
	}

	if err := copyDirContents(opts.Dir, targetDir); err != nil {
		return nil, fmt.Errorf("copy candidate package: %w", err)
	}

	goMod, err := buildSyntheticGoMod(opts, pkgInfo)
	if err != nil {
		return nil, fmt.Errorf("build synthetic go.mod: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		return nil, fmt.Errorf("write synthetic go.mod: %w", err)
	}

	// Copy go.sum from LibraryRoot if external deps exist and go.sum is present.
	if len(pkgInfo.ExternalImports) > 0 && opts.LibraryRoot != "" {
		srcSum := filepath.Join(opts.LibraryRoot, "go.sum")
		if data, err := os.ReadFile(srcSum); err == nil {
			_ = os.WriteFile(filepath.Join(tmpDir, "go.sum"), data, 0o644)
		}
	}

	// 1. go build ./...
	if out, err := runGoCmd(ctx, tmpDir, "build", "./..."); err != nil {
		res.errors = append(res.errors, model.QualityFinding{
			Rule:     "build",
			Severity: "error",
			Message:  fmt.Sprintf("go build failed: %s", summarizeCmdOutput(out, err)),
		})
		return res, nil
	}

	// 2. go vet ./...
	if out, err := runGoCmd(ctx, tmpDir, "vet", "./..."); err != nil {
		res.errors = append(res.errors, model.QualityFinding{
			Rule:     "vet",
			Severity: "error",
			Message:  fmt.Sprintf("go vet failed: %s", summarizeCmdOutput(out, err)),
		})
	} else {
		res.vetClean = true
	}

	// 3. go test -count=1 -coverprofile=cover.out ./... (with -race when supported)
	if opts.SkipTests {
		res.info = append(res.info, "tests skipped by caller")
		return res, nil
	}

	if !pkgInfo.HasTests {
		if opts.Policy.MinCoveragePct > 0 {
			res.errors = append(res.errors, model.QualityFinding{
				Rule:     "no-tests",
				Severity: "error",
				Message:  fmt.Sprintf("package has no Test* functions (minimum coverage %.1f%%)", opts.Policy.MinCoveragePct),
				Hint:     "add unit tests covering the package behavior",
			})
		} else {
			res.warnings = append(res.warnings, model.QualityFinding{
				Rule:     "no-tests",
				Severity: "warning",
				Message:  "package has no Test* functions",
			})
		}
		return res, nil
	}

	raceSupported, raceReason := detectRaceSupport(ctx)
	testArgs := []string{"test", "-count=1"}
	if raceSupported {
		testArgs = append(testArgs, "-race")
		res.raceChecked = true
	} else {
		res.raceChecked = false
		res.info = append(res.info, raceReason)
	}
	testArgs = append(testArgs, "-coverprofile=cover.out", "./...")

	if out, err := runGoCmd(ctx, tmpDir, testArgs...); err != nil {
		res.errors = append(res.errors, model.QualityFinding{
			Rule:     "test",
			Severity: "error",
			Message:  fmt.Sprintf("go test failed: %s", summarizeCmdOutput(out, err)),
		})
		return res, nil
	}
	res.testsPassed = true

	coverPath := filepath.Join(tmpDir, "cover.out")
	covPct, hasStmts, err := parseCoverageProfile(ctx, tmpDir, coverPath)
	if err != nil {
		res.info = append(res.info, fmt.Sprintf("could not parse coverage profile: %v", err))
		return res, nil
	}
	if !hasStmts {
		res.coveragePct = 0
		res.info = append(res.info, "coverage: package has 0 statements")
		return res, nil
	}

	res.coveragePct = covPct
	if opts.Policy.MinCoveragePct > 0 && covPct < opts.Policy.MinCoveragePct {
		res.errors = append(res.errors, model.QualityFinding{
			Rule:     "coverage",
			Severity: "error",
			Message:  fmt.Sprintf("statement coverage %.1f%% is below minimum %.1f%%", covPct, opts.Policy.MinCoveragePct),
			Hint:     "add tests covering untested branches",
		})
	}

	return res, nil
}

func buildSyntheticGoMod(opts ValidateOptions, pkgInfo *golang.PackageInfo) (string, error) {
	goVer := "1.24"
	if opts.Meta != nil && opts.Meta.Go != nil && strings.TrimSpace(opts.Meta.Go.MinGoVersion) != "" {
		goVer = strings.TrimSpace(opts.Meta.Go.MinGoVersion)
	}
	if opts.LibraryRoot != "" && len(pkgInfo.InternalImports) > 0 {
		if libVer := readGoVersionDirective(filepath.Join(opts.LibraryRoot, "go.mod")); libVer != "" && compareGoVersions(libVer, goVer) > 0 {
			goVer = libVer
		}
	}

	var b strings.Builder
	b.WriteString("module pcl.validate/check\n\n")
	fmt.Fprintf(&b, "go %s\n", goVer)

	var requires []string
	var replaces []string

	if len(pkgInfo.InternalImports) > 0 && opts.LibraryModule != "" && opts.LibraryRoot != "" {
		absRoot, err := filepath.Abs(opts.LibraryRoot)
		if err != nil {
			return "", fmt.Errorf("resolve library root %s: %w", opts.LibraryRoot, err)
		}
		requires = append(requires, fmt.Sprintf("\t%s v0.0.0", opts.LibraryModule))
		replaces = append(replaces, fmt.Sprintf("replace %s => %s", opts.LibraryModule, filepath.ToSlash(absRoot)))
	}

	if len(pkgInfo.ExternalImports) > 0 && opts.LibraryRoot != "" {
		extReqs := readExternalRequires(filepath.Join(opts.LibraryRoot, "go.mod"))
		requires = append(requires, extReqs...)
	}

	if len(requires) > 0 {
		b.WriteString("\nrequire (\n")
		for _, r := range requires {
			b.WriteString(r)
			b.WriteByte('\n')
		}
		b.WriteString(")\n")
	}
	if len(replaces) > 0 {
		b.WriteByte('\n')
		for _, rep := range replaces {
			b.WriteString(rep)
			b.WriteByte('\n')
		}
	}

	return b.String(), nil
}

func readExternalRequires(goModPath string) []string {
	f, err := os.Open(goModPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var requires []string
	inBlock := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "require (") {
			inBlock = true
			continue
		}
		if inBlock {
			if line == ")" {
				inBlock = false
				continue
			}
			requires = append(requires, "\t"+line)
			continue
		}
		if strings.HasPrefix(line, "require ") {
			req := strings.TrimSpace(strings.TrimPrefix(line, "require "))
			if req != "" {
				requires = append(requires, "\t"+req)
			}
		}
	}
	return requires
}

func readGoVersionDirective(goModPath string) string {
	f, err := os.Open(goModPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "go ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "go "))
		}
	}
	return ""
}

func compareGoVersions(a, b string) int {
	parse := func(v string) [3]int {
		parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "go"), ".")
		var out [3]int
		for i := 0; i < len(parts) && i < 3; i++ {
			n, _ := strconv.Atoi(parts[i])
			out[i] = n
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func detectRaceSupport(ctx context.Context) (bool, string) {
	out, err := exec.CommandContext(ctx, "go", "env", "CGO_ENABLED").Output()
	if err != nil {
		return false, "race detector skipped: failed to query CGO_ENABLED"
	}
	if strings.TrimSpace(string(out)) != "1" {
		return false, "race detector skipped: CGO_ENABLED is not 1"
	}

	if cc := strings.TrimSpace(os.Getenv("CC")); cc != "" {
		if _, err := exec.LookPath(cc); err == nil {
			return true, ""
		}
	}
	for _, compiler := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(compiler); err == nil {
			return true, ""
		}
	}
	return false, "race detector skipped: no C compiler (gcc/clang) found in PATH"
}

func parseCoverageProfile(ctx context.Context, dir, coverPath string) (float64, bool, error) {
	data, err := os.ReadFile(coverPath)
	if err != nil {
		return 0, false, err
	}
	nonHeader := 0
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "mode:") {
			continue
		}
		nonHeader++
	}
	if nonHeader == 0 {
		return 0, false, nil
	}

	out, err := runGoCmd(ctx, dir, "tool", "cover", "-func="+filepath.Base(coverPath))
	if err != nil {
		return 0, false, fmt.Errorf("go tool cover failed: %s", summarizeCmdOutput(out, err))
	}

	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "total:") {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				pctStr := strings.TrimSuffix(fields[len(fields)-1], "%")
				pct, err := strconv.ParseFloat(pctStr, 64)
				if err != nil {
					return 0, true, fmt.Errorf("parse coverage percentage %q: %w", pctStr, err)
				}
				return pct, true, nil
			}
		}
	}
	return 0, false, nil
}

func runGoCmd(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.Bytes(), err
}

func summarizeCmdOutput(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return err.Error()
	}
	if len(s) > 1200 {
		return s[:1200] + "..."
	}
	return s
}

func copyDirContents(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(srcDir, entry.Name())
		dstPath := filepath.Join(dstDir, entry.Name())
		if entry.IsDir() {
			if entry.Name() == "testdata" {
				if err := copyDirContents(srcPath, dstPath); err != nil {
					return err
				}
			}
			continue
		}
		if err := copySingleFile(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func copySingleFile(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
