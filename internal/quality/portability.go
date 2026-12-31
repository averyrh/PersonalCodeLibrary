package quality

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
)

type portabilityResult struct {
	errors   []model.QualityFinding
	warnings []model.QualityFinding
}

func checkPortability(dir string, pkgInfo *golang.PackageInfo, policy config.QualityPolicy, allows *allowIndex) (*portabilityResult, error) {
	res := &portabilityResult{}

	coupled := make(map[string]bool)
	for _, imp := range pkgInfo.AllImports {
		if isCoupledImport(imp.Path) {
			coupled[imp.Path] = true
			if allows.isAllowed(imp.File, imp.Line, "coupled-import") {
				continue
			}
			res.errors = append(res.errors, model.QualityFinding{
				Rule:     "coupled-import",
				Severity: "error",
				File:     imp.File,
				Line:     imp.Line,
				Message:  fmt.Sprintf("import %q is not portable (relative or /internal/ import)", imp.Path),
				Hint:     "depend only on standard library, external modules, or exported library packages",
			})
		}
	}

	// Flag external dependencies based on policy.
	firstRef := make(map[string]golang.ImportRef, len(pkgInfo.AllImports))
	for _, imp := range pkgInfo.AllImports {
		if _, exists := firstRef[imp.Path]; !exists {
			firstRef[imp.Path] = imp
		}
	}
	for _, ext := range pkgInfo.ExternalImports {
		if coupled[ext] {
			continue
		}
		ref := firstRef[ext]
		if allows.isAllowed(ref.File, ref.Line, "external-dep") {
			continue
		}
		severity := "warning"
		if !policy.AllowExternalDeps {
			severity = "error"
		}
		finding := model.QualityFinding{
			Rule:     "external-dep",
			Severity: severity,
			File:     ref.File,
			Line:     ref.Line,
			Message:  fmt.Sprintf("package depends on external module %q", ext),
			Hint:     "prefer standard library packages when possible for maximum portability",
		}
		if severity == "error" {
			res.errors = append(res.errors, finding)
		} else {
			res.warnings = append(res.warnings, finding)
		}
	}

	// Scan string literals in non-test files for hardcoded user paths.
	fset := token.NewFileSet()
	for _, name := range pkgInfo.GoFiles {
		fullPath := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, fullPath, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", fullPath, err)
		}

		importPositions := make(map[token.Pos]bool, len(file.Imports))
		for _, imp := range file.Imports {
			importPositions[imp.Path.Pos()] = true
		}

		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if importPositions[lit.Pos()] {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil {
				val = lit.Value
			}
			if hasHardcodedUserPath(val) {
				line := fset.Position(lit.Pos()).Line
				if allows.isAllowed(name, line, "hardcoded-path") {
					return true
				}
				res.errors = append(res.errors, model.QualityFinding{
					Rule:     "hardcoded-path",
					Severity: "error",
					File:     name,
					Line:     line,
					Message:  fmt.Sprintf("hardcoded user path found in string literal: %q", val),
					Hint:     "use os.UserHomeDir(), configuration, or function parameters instead",
				})
			}
			return true
		})
	}

	return res, nil
}

func isCoupledImport(impPath string) bool {
	if strings.HasPrefix(impPath, ".") {
		return true
	}
	if strings.Contains(impPath, "/internal/") || strings.HasSuffix(impPath, "/internal") {
		return true
	}
	return false
}

func hasHardcodedUserPath(s string) bool {
	lower := strings.ToLower(s)
	if strings.Contains(lower, `c:\users\`) || strings.Contains(lower, "c:/users/") {
		return true
	}
	if strings.Contains(s, "/Users/") || strings.Contains(s, "/home/") {
		return true
	}
	return false
}
