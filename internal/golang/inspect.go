package golang

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/avery/personal-code-library/internal/model"
)

// ImportRef records a single import statement found in a Go source file.
type ImportRef struct {
	Path string `json:"path"`
	File string `json:"file"`
	Line int    `json:"line"`
}

// PackageInfo summarizes the public API, documentation, imports, and tests of a Go package.
type PackageInfo struct {
	PackageName       string                 `json:"package_name"`
	PackageDoc        string                 `json:"package_doc,omitempty"`
	DocCoveragePct    float64                `json:"doc_coverage_pct"`
	ExportedSymbols   []model.ExportedSymbol `json:"exported_symbols"`
	MissingDocSymbols []string               `json:"missing_doc_symbols,omitempty"`
	StdlibImports     []string               `json:"stdlib_imports"`
	InternalImports   []string               `json:"internal_imports"`
	ExternalImports   []string               `json:"external_imports"`
	HasTests          bool                   `json:"has_tests"`
	HasExamples       bool                   `json:"has_examples"`
	ExampleSnippets   map[string]string      `json:"example_snippets,omitempty"`
	GoFiles           []string               `json:"go_files"`
	TestFiles         []string               `json:"test_files"`
	AllImports        []ImportRef            `json:"all_imports,omitempty"`
}

var (
	stdlibOnce sync.Once
	stdlibSet  map[string]struct{}
)

func loadStdlib() map[string]struct{} {
	stdlibOnce.Do(func() {
		cmd := exec.Command("go", "list", "std")
		out, err := cmd.Output()
		if err != nil {
			return
		}
		set := make(map[string]struct{})
		for _, line := range strings.Split(string(out), "\n") {
			pkg := strings.TrimSpace(line)
			if pkg != "" {
				set[pkg] = struct{}{}
			}
		}
		if len(set) > 0 {
			stdlibSet = set
		}
	})
	return stdlibSet
}

// IsStdlibImport reports whether importPath belongs to the Go standard library.
// It uses a cached `go list std` lookup and falls back to checking whether the
// first path segment contains a dot when `go list std` is unavailable.
func IsStdlibImport(importPath string) bool {
	if importPath == "" {
		return false
	}
	if set := loadStdlib(); len(set) > 0 {
		_, ok := set[importPath]
		return ok
	}
	first := importPath
	if idx := strings.IndexByte(importPath, '/'); idx >= 0 {
		first = importPath[:idx]
	}
	return !strings.ContainsRune(first, '.')
}

// InspectDir parses the Go files in dir and extracts package metadata,
// exported symbol signatures, documentation coverage, classified imports,
// and test/example information.
func InspectDir(dir, libraryModule string) (*PackageInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read directory %s: %w", dir, err)
	}

	info := &PackageInfo{
		ExportedSymbols: []model.ExportedSymbol{},
		StdlibImports:   []string{},
		InternalImports: []string{},
		ExternalImports: []string{},
		ExampleSnippets: make(map[string]string),
		GoFiles:         []string{},
		TestFiles:       []string{},
	}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		if strings.HasSuffix(name, "_test.go") {
			info.TestFiles = append(info.TestFiles, name)
		} else {
			info.GoFiles = append(info.GoFiles, name)
		}
	}
	sort.Strings(info.GoFiles)
	sort.Strings(info.TestFiles)

	fset := token.NewFileSet()
	var pkgFiles []*ast.File
	importSeen := make(map[string]struct{})
	internalPrefix := ""
	if libraryModule != "" {
		internalPrefix = strings.TrimSuffix(libraryModule, "/") + "/pkg/"
	}

	for _, name := range info.GoFiles {
		fullPath := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, fullPath, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", fullPath, err)
		}
		if info.PackageName == "" {
			info.PackageName = file.Name.Name
		}
		pkgFiles = append(pkgFiles, file)

		for _, imp := range file.Imports {
			impPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			pos := fset.Position(imp.Pos())
			info.AllImports = append(info.AllImports, ImportRef{
				Path: impPath,
				File: name,
				Line: pos.Line,
			})
			if _, ok := importSeen[impPath]; ok {
				continue
			}
			importSeen[impPath] = struct{}{}
			switch {
			case IsStdlibImport(impPath):
				info.StdlibImports = append(info.StdlibImports, impPath)
			case internalPrefix != "" && strings.HasPrefix(impPath, internalPrefix):
				info.InternalImports = append(info.InternalImports, impPath)
			default:
				info.ExternalImports = append(info.ExternalImports, impPath)
			}
		}
	}
	sort.Strings(info.StdlibImports)
	sort.Strings(info.InternalImports)
	sort.Strings(info.ExternalImports)

	if len(pkgFiles) > 0 {
		dpkg, err := doc.NewFromFiles(fset, pkgFiles, "", doc.AllMethods)
		if err != nil {
			return nil, fmt.Errorf("build package doc for %s: %w", dir, err)
		}
		info.PackageDoc = strings.TrimSpace(dpkg.Doc)
		extractDocSymbols(fset, dpkg, info)
	}

	for _, name := range info.TestFiles {
		fullPath := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, fullPath, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse test file %s: %w", fullPath, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			if strings.HasPrefix(fn.Name.Name, "Test") {
				info.HasTests = true
			}
			if strings.HasPrefix(fn.Name.Name, "Example") {
				info.HasExamples = true
				snippet := formatFuncBody(fset, fn)
				info.ExampleSnippets[fn.Name.Name] = snippet
			}
		}
	}

	if len(info.ExampleSnippets) == 0 {
		info.ExampleSnippets = nil
	}

	return info, nil
}

func extractDocSymbols(fset *token.FileSet, dpkg *doc.Package, info *PackageInfo) {
	var symbols []model.ExportedSymbol

	addValues := func(vals []*doc.Value, kind string) {
		for _, v := range vals {
			groupDoc := strings.TrimSpace(v.Doc)
			for _, spec := range v.Decl.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				specDoc := groupDoc
				if vs.Doc != nil && strings.TrimSpace(vs.Doc.Text()) != "" {
					specDoc = strings.TrimSpace(vs.Doc.Text())
				}
				for _, ident := range vs.Names {
					if !ident.IsExported() {
						continue
					}
					pos := fset.Position(ident.Pos())
					symbols = append(symbols, model.ExportedSymbol{
						Kind:      kind,
						Name:      ident.Name,
						Signature: formatValueSignature(fset, kind, ident.Name, vs),
						Doc:       specDoc,
						File:      filepath.Base(pos.Filename),
						Line:      pos.Line,
					})
				}
			}
		}
	}

	addFunc := func(fn *doc.Func) {
		pos := fset.Position(fn.Decl.Pos())
		kind := "func"
		recv := ""
		if fn.Recv != "" {
			kind = "method"
			recv = fn.Recv
		}
		symbols = append(symbols, model.ExportedSymbol{
			Kind:      kind,
			Name:      fn.Name,
			Receiver:  recv,
			Signature: formatFuncSignature(fset, fn.Decl),
			Doc:       strings.TrimSpace(fn.Doc),
			File:      filepath.Base(pos.Filename),
			Line:      pos.Line,
		})
	}

	addValues(dpkg.Consts, "const")
	addValues(dpkg.Vars, "var")
	for _, fn := range dpkg.Funcs {
		addFunc(fn)
	}
	for _, typ := range dpkg.Types {
		var ts *ast.TypeSpec
		for _, spec := range typ.Decl.Specs {
			if candidate, ok := spec.(*ast.TypeSpec); ok && candidate.Name.Name == typ.Name {
				ts = candidate
				break
			}
		}
		if ts != nil {
			pos := fset.Position(ts.Pos())
			symbols = append(symbols, model.ExportedSymbol{
				Kind:      "type",
				Name:      typ.Name,
				Signature: formatTypeSignature(fset, ts),
				Doc:       strings.TrimSpace(typ.Doc),
				File:      filepath.Base(pos.Filename),
				Line:      pos.Line,
			})
		}
		addValues(typ.Consts, "const")
		addValues(typ.Vars, "var")
		for _, fn := range typ.Funcs {
			addFunc(fn)
		}
		for _, fn := range typ.Methods {
			addFunc(fn)
		}
	}

	sort.Slice(symbols, func(i, j int) bool {
		if symbols[i].Kind != symbols[j].Kind {
			return symbols[i].Kind < symbols[j].Kind
		}
		if symbols[i].Receiver != symbols[j].Receiver {
			return symbols[i].Receiver < symbols[j].Receiver
		}
		return symbols[i].Name < symbols[j].Name
	})

	info.ExportedSymbols = symbols
	if len(symbols) == 0 {
		info.DocCoveragePct = 100.0
		return
	}

	documented := 0
	for _, sym := range symbols {
		if strings.TrimSpace(sym.Doc) != "" {
			documented++
		} else {
			label := sym.Name
			if sym.Receiver != "" {
				label = sym.Receiver + "." + sym.Name
			}
			info.MissingDocSymbols = append(info.MissingDocSymbols, label)
		}
	}
	info.DocCoveragePct = float64(documented) / float64(len(symbols)) * 100.0
}

func formatFuncSignature(fset *token.FileSet, decl *ast.FuncDecl) string {
	clone := *decl
	clone.Body = nil
	clone.Doc = nil
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, &clone); err != nil {
		return decl.Name.Name
	}
	return strings.TrimSpace(buf.String())
}

func formatTypeSignature(fset *token.FileSet, ts *ast.TypeSpec) string {
	clone := *ts
	clone.Doc = nil
	clone.Comment = nil
	gd := &ast.GenDecl{
		Tok:   token.TYPE,
		Specs: []ast.Spec{&clone},
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, gd); err != nil {
		return "type " + ts.Name.Name
	}
	return strings.TrimSpace(buf.String())
}

func formatValueSignature(fset *token.FileSet, kind, name string, vs *ast.ValueSpec) string {
	tok := token.VAR
	if kind == "const" {
		tok = token.CONST
	}
	spec := &ast.ValueSpec{
		Names: []*ast.Ident{ast.NewIdent(name)},
		Type:  vs.Type,
	}
	gd := &ast.GenDecl{
		Tok:   tok,
		Specs: []ast.Spec{spec},
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, gd); err != nil {
		return kind + " " + name
	}
	return strings.TrimSpace(buf.String())
}

func formatFuncBody(fset *token.FileSet, fn *ast.FuncDecl) string {
	clone := *fn
	clone.Doc = nil
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, &clone); err != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}
