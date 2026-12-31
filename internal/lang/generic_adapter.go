package lang

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/quality"
)

var genericTodoPattern = regexp.MustCompile(`\b(TODO|FIXME|HACK|XXX)\b`)

// GenericAdapter provides baseline validation for non-Go languages.
type GenericAdapter struct {
	lang          string
	commentPrefix string
	extensions    []string
}

// NewGenericAdapter constructs a GenericAdapter for lang with the given comment
// prefix and optional source file extensions.
func NewGenericAdapter(lang, commentPrefix string, extensions ...string) *GenericAdapter {
	exts := make([]string, 0, len(extensions))
	for _, e := range extensions {
		if e != "" {
			exts = append(exts, strings.ToLower(e))
		}
	}
	return &GenericAdapter{
		lang:          strings.ToLower(strings.TrimSpace(lang)),
		commentPrefix: commentPrefix,
		extensions:    exts,
	}
}

// Language returns the adapter's normalized language identifier.
func (a *GenericAdapter) Language() string {
	return a.lang
}

// CommentPrefix returns the single-line comment prefix for the language.
func (a *GenericAdapter) CommentPrefix() string {
	return a.commentPrefix
}

// InspectMetadata verifies that dir contains at least one non-empty source file.
func (a *GenericAdapter) InspectMetadata(dir string) error {
	sources, err := a.findSourceFiles(dir)
	if err != nil {
		return err
	}
	if len(sources) == 0 {
		return fmt.Errorf("directory %s contains no %s source files", dir, a.lang)
	}
	return nil
}

// Validate checks non-empty source files, README/meta presence, hardcoded user
// paths, and TODO/FIXME/HACK/XXX markers.
func (a *GenericAdapter) Validate(_ context.Context, opts quality.ValidateOptions) (*model.QualityReport, error) {
	report := &model.QualityReport{
		Errors:   []model.QualityFinding{},
		Warnings: []model.QualityFinding{},
		Metrics: model.QualitySummary{
			ValidatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}

	entries, err := os.ReadDir(opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("read directory %s: %w", opts.Dir, err)
	}

	hasMeta := false
	hasReadme := false
	var sourceFiles []string

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if lower == "meta.json" {
			hasMeta = true
			continue
		}
		if strings.HasPrefix(lower, "readme") {
			hasReadme = true
			continue
		}
		if a.isSourceFile(name) {
			sourceFiles = append(sourceFiles, name)
		}
	}

	if len(sourceFiles) == 0 {
		report.Errors = append(report.Errors, model.QualityFinding{
			Rule:     "no-source",
			Severity: "error",
			Message:  fmt.Sprintf("directory contains no %s source files", a.lang),
		})
	}

	if !hasMeta && opts.Meta == nil {
		report.Warnings = append(report.Warnings, model.QualityFinding{
			Rule:     "missing-meta",
			Severity: "warning",
			Message:  "entry is missing meta.json",
		})
	}
	if !hasReadme {
		report.Warnings = append(report.Warnings, model.QualityFinding{
			Rule:     "missing-readme",
			Severity: "warning",
			Message:  "entry is missing a README file",
		})
	}

	for _, name := range sourceFiles {
		fullPath := filepath.Join(opts.Dir, name)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			report.Errors = append(report.Errors, model.QualityFinding{
				Rule:     "read-error",
				Severity: "error",
				File:     name,
				Message:  fmt.Sprintf("failed to read source file: %v", err),
			})
			continue
		}
		content := string(data)
		if strings.TrimSpace(content) == "" {
			report.Errors = append(report.Errors, model.QualityFinding{
				Rule:     "empty-source",
				Severity: "error",
				File:     name,
				Message:  "source file is empty",
			})
			continue
		}

		lines := strings.Split(content, "\n")
		for idx, line := range lines {
			lineNum := idx + 1
			if containsHardcodedPath(line) {
				report.Errors = append(report.Errors, model.QualityFinding{
					Rule:     "hardcoded-path",
					Severity: "error",
					File:     name,
					Line:     lineNum,
					Message:  "hardcoded user path found in source file",
				})
			}
			if loc := genericTodoPattern.FindString(line); loc != "" {
				report.Warnings = append(report.Warnings, model.QualityFinding{
					Rule:     "todo-comment",
					Severity: "warning",
					File:     name,
					Line:     lineNum,
					Message:  fmt.Sprintf("unresolved %s marker in source file", loc),
				})
			}
		}
	}

	report.Passed = len(report.Errors) == 0
	return report, nil
}

func (a *GenericAdapter) findSourceFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read directory %s: %w", dir, err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if lower == "meta.json" || strings.HasPrefix(lower, "readme") {
			continue
		}
		if a.isSourceFile(name) {
			out = append(out, name)
		}
	}
	return out, nil
}

func (a *GenericAdapter) isSourceFile(name string) bool {
	if len(a.extensions) == 0 {
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, allowed := range a.extensions {
		if ext == allowed {
			return true
		}
	}
	return false
}

func containsHardcodedPath(s string) bool {
	lower := strings.ToLower(s)
	if strings.Contains(lower, `c:\users\`) || strings.Contains(lower, "c:/users/") {
		return true
	}
	if strings.Contains(s, "/Users/") || strings.Contains(s, "/home/") {
		return true
	}
	return false
}
