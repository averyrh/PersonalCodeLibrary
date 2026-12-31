package quality

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
)

var (
	todoPattern  = regexp.MustCompile(`\b(TODO|FIXME|HACK|XXX)\b`)
	allowPattern = regexp.MustCompile(`^//\s*pcl:allow(?:\s+(\S+)(?:\s+(.*))?)?$`)
)

type allowRule struct {
	rule   string
	reason string
	line   int
}

type allowIndex struct {
	// byFileLine maps filename -> line -> list of valid allow rules on that line.
	byFileLine map[string]map[int][]allowRule
}

func newAllowIndex() *allowIndex {
	return &allowIndex{
		byFileLine: make(map[string]map[int][]allowRule),
	}
}

func (a *allowIndex) add(file string, line int, rule, reason string) {
	if a.byFileLine[file] == nil {
		a.byFileLine[file] = make(map[int][]allowRule)
	}
	a.byFileLine[file][line] = append(a.byFileLine[file][line], allowRule{
		rule:   rule,
		reason: reason,
		line:   line,
	})
}

func (a *allowIndex) isAllowed(file string, line int, rule string) bool {
	if a == nil {
		return false
	}
	lines := a.byFileLine[file]
	if lines == nil {
		return false
	}
	for _, checkLine := range []int{line, line - 1} {
		for _, r := range lines[checkLine] {
			if r.rule == rule {
				return true
			}
		}
	}
	return false
}

type astCheckResult struct {
	errors          []model.QualityFinding
	warnings        []model.QualityFinding
	maxCyclomatic   int
	maxNestingDepth int
	maxFuncLines    int
	allows          *allowIndex
}

func checkAST(dir string, pkgInfo *golang.PackageInfo, category string, policy config.QualityPolicy) (*astCheckResult, error) {
	res := &astCheckResult{
		allows: newAllowIndex(),
	}

	fset := token.NewFileSet()
	type parsedFile struct {
		name string
		src  []byte
		file *ast.File
	}
	parsed := make([]parsedFile, 0, len(pkgInfo.GoFiles))

	for _, name := range pkgInfo.GoFiles {
		fullPath := filepath.Join(dir, name)
		src, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", fullPath, err)
		}
		file, err := parser.ParseFile(fset, fullPath, src, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", fullPath, err)
		}
		collectAllowDirectives(fset, name, file, res)
		parsed = append(parsed, parsedFile{name: name, src: src, file: file})
	}

	checkGoDoc(pkgInfo, res)

	relaxDebugIO := category == "cli" || category == "logging"
	for _, pf := range parsed {
		checkComments(fset, pf.name, pf.file, res)
		checkFileDecls(fset, pf.name, pf.src, pf.file, policy, relaxDebugIO, res)
	}

	return res, nil
}

func collectAllowDirectives(fset *token.FileSet, fileName string, file *ast.File, res *astCheckResult) {
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			text := strings.TrimSpace(c.Text)
			if !strings.HasPrefix(text, "//") {
				continue
			}
			m := allowPattern.FindStringSubmatch(text)
			if m == nil {
				continue
			}
			line := fset.Position(c.Pos()).Line
			rule := strings.TrimSpace(m[1])
			reason := strings.TrimSpace(m[2])
			if rule == "" || reason == "" {
				res.errors = append(res.errors, model.QualityFinding{
					Rule:     "allow-directive",
					Severity: "error",
					File:     fileName,
					Line:     line,
					Message:  "pcl:allow directive requires both a rule name and a non-empty reason",
					Hint:     "use: //pcl:allow <rule> <reason>",
				})
				continue
			}
			res.allows.add(fileName, line, rule, reason)
		}
	}
}

func checkGoDoc(pkgInfo *golang.PackageInfo, res *astCheckResult) {
	if len(pkgInfo.GoFiles) > 0 && strings.TrimSpace(pkgInfo.PackageDoc) == "" {
		firstFile := pkgInfo.GoFiles[0]
		if !res.allows.isAllowed(firstFile, 1, "package-doc") {
			res.errors = append(res.errors, model.QualityFinding{
				Rule:     "package-doc",
				Severity: "error",
				File:     firstFile,
				Line:     1,
				Message:  fmt.Sprintf("package %q is missing a package doc comment", pkgInfo.PackageName),
				Hint:     fmt.Sprintf("add a comment starting with \"// Package %s ...\" above the package clause", pkgInfo.PackageName),
			})
		}
	}

	for _, sym := range pkgInfo.ExportedSymbols {
		label := sym.Name
		if sym.Receiver != "" {
			label = sym.Receiver + "." + sym.Name
		}
		docText := strings.TrimSpace(sym.Doc)
		if docText == "" {
			if res.allows.isAllowed(sym.File, sym.Line, "godoc-missing") {
				continue
			}
			res.errors = append(res.errors, model.QualityFinding{
				Rule:     "godoc-missing",
				Severity: "error",
				File:     sym.File,
				Line:     sym.Line,
				Symbol:   label,
				Message:  fmt.Sprintf("exported %s %s is missing a GoDoc comment", sym.Kind, label),
				Hint:     fmt.Sprintf("add a comment starting with \"// %s ...\"", sym.Name),
			})
			continue
		}
		if !strings.HasPrefix(docText, sym.Name) && !res.allows.isAllowed(sym.File, sym.Line, "godoc-prefix") {
			res.warnings = append(res.warnings, model.QualityFinding{
				Rule:     "godoc-prefix",
				Severity: "warning",
				File:     sym.File,
				Line:     sym.Line,
				Symbol:   label,
				Message:  fmt.Sprintf("GoDoc comment for %s %s should begin with %q", sym.Kind, label, sym.Name),
			})
		}
	}
}

func checkComments(fset *token.FileSet, fileName string, file *ast.File, res *astCheckResult) {
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if allowPattern.MatchString(strings.TrimSpace(c.Text)) {
				continue
			}
			lines := strings.Split(c.Text, "\n")
			startLine := fset.Position(c.Pos()).Line
			for i, lineText := range lines {
				loc := todoPattern.FindString(lineText)
				if loc == "" {
					continue
				}
				lineNum := startLine + i
				if res.allows.isAllowed(fileName, lineNum, "todo-comment") {
					continue
				}
				res.errors = append(res.errors, model.QualityFinding{
					Rule:     "todo-comment",
					Severity: "error",
					File:     fileName,
					Line:     lineNum,
					Message:  fmt.Sprintf("unresolved %s comment in non-test code", loc),
					Hint:     "resolve the marker before publishing or add //pcl:allow todo-comment <reason>",
				})
			}
		}
	}
}

func checkFileDecls(fset *token.FileSet, fileName string, src []byte, file *ast.File, policy config.QualityPolicy, relaxDebugIO bool, res *astCheckResult) {
	fmtAliases := make(map[string]bool)
	logAliases := make(map[string]bool)
	for _, imp := range file.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if impPath != "fmt" && impPath != "log" {
			continue
		}
		alias := impPath
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				continue
			}
			alias = imp.Name.Name
		}
		if impPath == "fmt" {
			fmtAliases[alias] = true
		} else {
			logAliases[alias] = true
		}
	}

	srcLines := strings.Split(string(src), "\n")

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		fnLine := fset.Position(fn.Pos()).Line
		fnName := fn.Name.Name

		if fn.Recv == nil && fnName == "init" {
			if !res.allows.isAllowed(fileName, fnLine, "init-func") {
				res.warnings = append(res.warnings, model.QualityFinding{
					Rule:     "init-func",
					Severity: "warning",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  "avoid init() functions in library packages; prefer explicit constructors",
				})
			}
		}

		// Parameter count check.
		params := countParams(fn.Type.Params)
		if policy.WarnParamCount > 0 && params > policy.WarnParamCount && !res.allows.isAllowed(fileName, fnLine, "param-count") {
			res.warnings = append(res.warnings, model.QualityFinding{
				Rule:     "param-count",
				Severity: "warning",
				File:     fileName,
				Line:     fnLine,
				Symbol:   fnName,
				Message:  fmt.Sprintf("function %s has %d parameters (warn > %d)", fnName, params, policy.WarnParamCount),
				Hint:     "consider grouping parameters into an options struct",
			})
		}

		if fn.Body == nil {
			continue
		}

		// Cyclomatic complexity.
		cc := cyclomaticComplexity(fn.Body)
		if cc > res.maxCyclomatic {
			res.maxCyclomatic = cc
		}
		if !res.allows.isAllowed(fileName, fnLine, "cyclomatic") {
			if policy.MaxCyclomatic > 0 && cc > policy.MaxCyclomatic {
				res.errors = append(res.errors, model.QualityFinding{
					Rule:     "cyclomatic",
					Severity: "error",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  fmt.Sprintf("function %s cyclomatic complexity is %d (max %d)", fnName, cc, policy.MaxCyclomatic),
					Hint:     "decompose branches into smaller helper functions",
				})
			} else if policy.WarnCyclomatic > 0 && cc > policy.WarnCyclomatic {
				res.warnings = append(res.warnings, model.QualityFinding{
					Rule:     "cyclomatic",
					Severity: "warning",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  fmt.Sprintf("function %s cyclomatic complexity is %d (warn > %d)", fnName, cc, policy.WarnCyclomatic),
				})
			}
		}

		// Control-flow nesting depth.
		depth := maxNestingDepth(fn.Body)
		if depth > res.maxNestingDepth {
			res.maxNestingDepth = depth
		}
		if !res.allows.isAllowed(fileName, fnLine, "nesting-depth") {
			if policy.MaxNestingDepth > 0 && depth > policy.MaxNestingDepth {
				res.errors = append(res.errors, model.QualityFinding{
					Rule:     "nesting-depth",
					Severity: "error",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  fmt.Sprintf("function %s nesting depth is %d (max %d)", fnName, depth, policy.MaxNestingDepth),
					Hint:     "use early returns or extract inner blocks into helpers",
				})
			} else if policy.WarnNestingDepth > 0 && depth > policy.WarnNestingDepth {
				res.warnings = append(res.warnings, model.QualityFinding{
					Rule:     "nesting-depth",
					Severity: "warning",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  fmt.Sprintf("function %s nesting depth is %d (warn > %d)", fnName, depth, policy.WarnNestingDepth),
				})
			}
		}

		// Function body non-blank, non-comment LOC.
		loc := countFuncBodyLines(fset, srcLines, fn.Body)
		if loc > res.maxFuncLines {
			res.maxFuncLines = loc
		}
		if !res.allows.isAllowed(fileName, fnLine, "func-lines") {
			if policy.MaxFuncLines > 0 && loc > policy.MaxFuncLines {
				res.errors = append(res.errors, model.QualityFinding{
					Rule:     "func-lines",
					Severity: "error",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  fmt.Sprintf("function %s has %d non-blank, non-comment lines (max %d)", fnName, loc, policy.MaxFuncLines),
					Hint:     "split into cohesive helper functions",
				})
			} else if policy.WarnFuncLines > 0 && loc > policy.WarnFuncLines {
				res.warnings = append(res.warnings, model.QualityFinding{
					Rule:     "func-lines",
					Severity: "warning",
					File:     fileName,
					Line:     fnLine,
					Symbol:   fnName,
					Message:  fmt.Sprintf("function %s has %d non-blank, non-comment lines (warn > %d)", fnName, loc, policy.WarnFuncLines),
				})
			}
		}

		// panic(...) and fmt.Print*/log.Print* checks.
		isMust := strings.HasPrefix(fnName, "Must")
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			callLine := fset.Position(call.Pos()).Line

			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "panic" {
				if !isMust && !res.allows.isAllowed(fileName, callLine, "panic") {
					res.errors = append(res.errors, model.QualityFinding{
						Rule:     "panic",
						Severity: "error",
						File:     fileName,
						Line:     callLine,
						Symbol:   fnName,
						Message:  fmt.Sprintf("panic() called in non-Must function %s", fnName),
						Hint:     "return an error instead, or rename to Must* if panicking is intentional",
					})
				}
				return true
			}

			if !relaxDebugIO {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					if pkgIdent, ok := sel.X.(*ast.Ident); ok {
						if (fmtAliases[pkgIdent.Name] || logAliases[pkgIdent.Name]) && strings.HasPrefix(sel.Sel.Name, "Print") {
							if !res.allows.isAllowed(fileName, callLine, "debug-io") {
								res.errors = append(res.errors, model.QualityFinding{
									Rule:     "debug-io",
									Severity: "error",
									File:     fileName,
									Line:     callLine,
									Symbol:   fnName,
									Message:  fmt.Sprintf("debug I/O call %s.%s in non-test library code", pkgIdent.Name, sel.Sel.Name),
									Hint:     "remove debug printing or pass an io.Writer / logger explicitly",
								})
							}
						}
					}
				}
			}

			return true
		})
	}
}

func countParams(fields *ast.FieldList) int {
	if fields == nil {
		return 0
	}
	count := 0
	for _, f := range fields.List {
		if len(f.Names) == 0 {
			count++
		} else {
			count += len(f.Names)
		}
	}
	return count
}

func cyclomaticComplexity(body *ast.BlockStmt) int {
	cc := 1
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
			return false
		}
		switch node := n.(type) {
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
			cc++
		case *ast.CaseClause:
			if node.List != nil {
				cc++
			}
		case *ast.CommClause:
			if node.Comm != nil {
				cc++
			}
		case *ast.BinaryExpr:
			if node.Op == token.LAND || node.Op == token.LOR {
				cc++
			}
		}
		return true
	})
	return cc
}

func maxNestingDepth(body *ast.BlockStmt) int {
	maxD := 0
	var walk func(n ast.Node, depth int)
	walk = func(n ast.Node, depth int) {
		if n == nil {
			return
		}
		switch node := n.(type) {
		case *ast.FuncLit:
			return
		case *ast.BlockStmt:
			for _, stmt := range node.List {
				walk(stmt, depth)
			}
		case *ast.IfStmt:
			cur := depth + 1
			if cur > maxD {
				maxD = cur
			}
			walk(node.Body, cur)
			if node.Else != nil {
				if elseIf, ok := node.Else.(*ast.IfStmt); ok {
					// Flat else-if chain stays at the same nesting depth.
					walk(elseIf, depth)
				} else {
					walk(node.Else, cur)
				}
			}
		case *ast.ForStmt:
			cur := depth + 1
			if cur > maxD {
				maxD = cur
			}
			walk(node.Body, cur)
		case *ast.RangeStmt:
			cur := depth + 1
			if cur > maxD {
				maxD = cur
			}
			walk(node.Body, cur)
		case *ast.SwitchStmt:
			cur := depth + 1
			if cur > maxD {
				maxD = cur
			}
			walk(node.Body, cur)
		case *ast.TypeSwitchStmt:
			cur := depth + 1
			if cur > maxD {
				maxD = cur
			}
			walk(node.Body, cur)
		case *ast.SelectStmt:
			cur := depth + 1
			if cur > maxD {
				maxD = cur
			}
			walk(node.Body, cur)
		case *ast.CaseClause:
			for _, stmt := range node.Body {
				walk(stmt, depth)
			}
		case *ast.CommClause:
			for _, stmt := range node.Body {
				walk(stmt, depth)
			}
		case *ast.LabeledStmt:
			walk(node.Stmt, depth)
		case *ast.DeferStmt:
			// Ignore.
		default:
			// Other statements cannot contain nested control flow without a FuncLit.
		}
	}
	walk(body, 0)
	return maxD
}

func countFuncBodyLines(fset *token.FileSet, srcLines []string, body *ast.BlockStmt) int {
	start := fset.Position(body.Lbrace).Line
	end := fset.Position(body.Rbrace).Line
	if start <= 0 || end <= start || start > len(srcLines) {
		return 0
	}
	if end > len(srcLines) {
		end = len(srcLines)
	}

	count := 0
	inBlockComment := false
	for lineIdx := start; lineIdx < end-1; lineIdx++ {
		trimmed := strings.TrimSpace(srcLines[lineIdx])
		if trimmed == "" {
			continue
		}
		if inBlockComment {
			if endIdx := strings.Index(trimmed, "*/"); endIdx >= 0 {
				inBlockComment = false
				rest := strings.TrimSpace(trimmed[endIdx+2:])
				if rest == "" || strings.HasPrefix(rest, "//") {
					continue
				}
			} else {
				continue
			}
		}
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "/*") {
			if endIdx := strings.Index(trimmed[2:], "*/"); endIdx >= 0 {
				rest := strings.TrimSpace(trimmed[2+endIdx+2:])
				if rest == "" || strings.HasPrefix(rest, "//") {
					continue
				}
			} else {
				inBlockComment = true
				continue
			}
		}
		count++
	}
	return count
}
