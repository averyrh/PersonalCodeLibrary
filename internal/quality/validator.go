package quality

import (
	"bytes"
	"context"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
)

// SimilarFinder searches an existing library for entries overlapping with candidate.
type SimilarFinder func(candidate model.EntryMeta, limit int) []model.SimilarMatch

// ValidateOptions configures ValidateGoPackage.
type ValidateOptions struct {
	Dir           string
	Category      string
	Name          string
	LibraryRoot   string
	LibraryModule string
	Policy        config.QualityPolicy
	Meta          *model.EntryMeta
	Fix           bool
	SkipTests     bool
	FindSimilar   SimilarFinder
}

// ValidateGoPackage validates a Go library package for formatting, GoDoc
// completeness, AST readability rules, portability, isolated build/vet/test/
// coverage, metadata completeness, and similarity to existing entries.
func ValidateGoPackage(ctx context.Context, opts ValidateOptions) (*model.QualityReport, error) {
	report := &model.QualityReport{
		Errors:   []model.QualityFinding{},
		Warnings: []model.QualityFinding{},
		Metrics: model.QualitySummary{
			ValidatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}

	pkgInfo, err := golang.InspectDir(opts.Dir, opts.LibraryModule)
	if err != nil {
		return nil, fmt.Errorf("inspect package %s: %w", opts.Dir, err)
	}
	report.Metrics.DocCoveragePct = pkgInfo.DocCoveragePct

	if len(pkgInfo.GoFiles) == 0 {
		report.Errors = append(report.Errors, model.QualityFinding{
			Rule:     "no-source",
			Severity: "error",
			Message:  "package contains no non-test .go files",
		})
		report.Passed = false
		return report, nil
	}

	// 1. In-process gofmt check (and auto-fix when Fix=true).
	gofmtClean, fmtFindings, fmtInfo := checkGofmt(opts.Dir, pkgInfo, opts.Fix)
	report.Metrics.GofmtClean = gofmtClean
	report.Errors = append(report.Errors, fmtFindings...)
	report.Info = append(report.Info, fmtInfo...)

	// 2. AST readability & GoDoc checks.
	astRes, err := checkAST(opts.Dir, pkgInfo, opts.Category, opts.Policy)
	if err != nil {
		return nil, fmt.Errorf("ast check %s: %w", opts.Dir, err)
	}
	report.Errors = append(report.Errors, astRes.errors...)
	report.Warnings = append(report.Warnings, astRes.warnings...)
	report.Metrics.MaxCyclomatic = astRes.maxCyclomatic
	report.Metrics.MaxNestingDepth = astRes.maxNestingDepth
	report.Metrics.MaxFuncLines = astRes.maxFuncLines

	// 3. Portability checks.
	portRes, err := checkPortability(opts.Dir, pkgInfo, opts.Policy, astRes.allows)
	if err != nil {
		return nil, fmt.Errorf("portability check %s: %w", opts.Dir, err)
	}
	report.Errors = append(report.Errors, portRes.errors...)
	report.Warnings = append(report.Warnings, portRes.warnings...)

	// 4. Isolated build/vet/test/coverage checks.
	runRes, err := runIsolatedChecks(ctx, opts, pkgInfo)
	if err != nil {
		return nil, fmt.Errorf("isolated checks %s: %w", opts.Dir, err)
	}
	report.Errors = append(report.Errors, runRes.errors...)
	report.Warnings = append(report.Warnings, runRes.warnings...)
	report.Info = append(report.Info, runRes.info...)
	report.Metrics.GoVetClean = runRes.vetClean
	report.Metrics.TestsPassed = runRes.testsPassed
	report.Metrics.RaceChecked = runRes.raceChecked
	report.Metrics.CoveragePct = runRes.coveragePct

	// 5. Require examples policy check.
	if opts.Policy.RequireExamples && !pkgInfo.HasExamples {
		report.Errors = append(report.Errors, model.QualityFinding{
			Rule:     "examples",
			Severity: "error",
			Message:  "package has no Example* functions (require_examples is enabled)",
			Hint:     "add a testable Example* function in *_test.go",
		})
	}

	// 6. Metadata completeness check (when Meta != nil).
	if opts.Meta != nil {
		metaErrs := checkMetadata(*opts.Meta)
		report.Errors = append(report.Errors, metaErrs...)
	}

	// 7. Duplicate/overlap check via FindSimilar.
	if opts.FindSimilar != nil && opts.Meta != nil {
		matches := opts.FindSimilar(*opts.Meta, 5)
		for _, m := range matches {
			if m.ID == opts.Meta.ID {
				continue
			}
			report.SimilarEntries = append(report.SimilarEntries, m)
			report.Warnings = append(report.Warnings, model.QualityFinding{
				Rule:     "similar-entry",
				Severity: "warning",
				Message:  fmt.Sprintf("similar existing entry %s (score %.2f): %s", m.ID, m.Score, m.Reason),
			})
		}
	}

	report.Passed = len(report.Errors) == 0
	return report, nil
}

func checkGofmt(dir string, pkgInfo *golang.PackageInfo, fix bool) (bool, []model.QualityFinding, []string) {
	allFiles := make([]string, 0, len(pkgInfo.GoFiles)+len(pkgInfo.TestFiles))
	allFiles = append(allFiles, pkgInfo.GoFiles...)
	allFiles = append(allFiles, pkgInfo.TestFiles...)

	var findings []model.QualityFinding
	var info []string
	clean := true

	for _, name := range allFiles {
		fullPath := filepath.Join(dir, name)
		src, err := os.ReadFile(fullPath)
		if err != nil {
			clean = false
			findings = append(findings, model.QualityFinding{
				Rule:     "gofmt",
				Severity: "error",
				File:     name,
				Message:  fmt.Sprintf("read file for gofmt check: %v", err),
			})
			continue
		}
		formatted, err := format.Source(src)
		if err != nil {
			clean = false
			findings = append(findings, model.QualityFinding{
				Rule:     "gofmt",
				Severity: "error",
				File:     name,
				Message:  fmt.Sprintf("syntax error during gofmt check: %v", err),
			})
			continue
		}
		if bytes.Equal(src, formatted) {
			continue
		}
		if fix {
			if err := os.WriteFile(fullPath, formatted, 0o644); err != nil {
				clean = false
				findings = append(findings, model.QualityFinding{
					Rule:     "gofmt",
					Severity: "error",
					File:     name,
					Message:  fmt.Sprintf("failed to write formatted file: %v", err),
				})
				continue
			}
			info = append(info, fmt.Sprintf("gofmt: formatted %s", name))
			continue
		}
		clean = false
		findings = append(findings, model.QualityFinding{
			Rule:     "gofmt",
			Severity: "error",
			File:     name,
			Message:  "file is not gofmt-formatted",
			Hint:     "run with --fix or execute gofmt -w on the file",
		})
	}
	return clean, findings, info
}

func checkMetadata(meta model.EntryMeta) []model.QualityFinding {
	var errs []model.QualityFinding
	addErr := func(field, msg string) {
		errs = append(errs, model.QualityFinding{
			Rule:     "metadata",
			Severity: "error",
			File:     "meta.json",
			Message:  fmt.Sprintf("%s: %s", field, msg),
		})
	}

	if err := model.ValidateID(meta.ID); err != nil {
		addErr("id", err.Error())
	}
	if err := model.ValidateSegment(meta.Category); err != nil {
		addErr("category", err.Error())
	}
	if err := model.ValidateSegment(meta.Name); err != nil {
		addErr("name", err.Error())
	}
	if _, _, _, err := model.ParseSemVer(meta.Version); err != nil {
		addErr("version", err.Error())
	}
	if strings.TrimSpace(meta.Language) == "" {
		addErr("language", "must not be empty")
	}
	if strings.TrimSpace(meta.Title) == "" {
		addErr("title", "must not be empty")
	}
	if strings.TrimSpace(meta.Summary) == "" {
		addErr("summary", "must not be empty")
	}
	return errs
}
