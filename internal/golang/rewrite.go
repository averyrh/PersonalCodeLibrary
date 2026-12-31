package golang

import (
	"bytes"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// RewriteOptions configures AST-based rewriting of a Go source file.
type RewriteOptions struct {
	NewPackageName string
	ImportMap      map[string]string
	HeaderLines    []string
}

// RewriteFile rewrites the package name (preserving black-box _test suffixes)
// and mapped import paths (preserving import aliases), formats the output with
// go/format, and injects HeaderLines BELOW any leading //go:build or // +build
// constraint lines with blank-line separation.
func RewriteFile(filename string, src []byte, opts RewriteOptions) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", filename, err)
	}

	if opts.NewPackageName != "" {
		base := strings.TrimSuffix(opts.NewPackageName, "_test")
		if strings.HasSuffix(file.Name.Name, "_test") {
			file.Name.Name = base + "_test"
		} else {
			file.Name.Name = base
		}
	}

	if len(opts.ImportMap) > 0 {
		for _, spec := range file.Imports {
			oldPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			if newPath, ok := opts.ImportMap[oldPath]; ok {
				spec.Path.Value = strconv.Quote(newPath)
			}
		}
	}

	var buf bytes.Buffer
	if err := format.Node(&buf, fset, file); err != nil {
		return nil, fmt.Errorf("format %s: %w", filename, err)
	}

	if len(opts.HeaderLines) == 0 {
		return buf.Bytes(), nil
	}

	return injectHeaderLines(buf.Bytes(), opts.HeaderLines), nil
}

func isBuildConstraintLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "//go:build") || strings.HasPrefix(trimmed, "// +build")
}

func injectHeaderLines(formatted []byte, headerLines []string) []byte {
	lines := strings.Split(string(formatted), "\n")
	var buildLines []string
	idx := 0
	for idx < len(lines) {
		line := lines[idx]
		if isBuildConstraintLine(line) {
			buildLines = append(buildLines, line)
			idx++
			continue
		}
		if strings.TrimSpace(line) == "" && len(buildLines) > 0 {
			// Peek ahead to see if another build constraint follows.
			next := idx + 1
			for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
				next++
			}
			if next < len(lines) && isBuildConstraintLine(lines[next]) {
				buildLines = append(buildLines, line)
				idx++
				continue
			}
		}
		break
	}

	// Skip blank lines right before the rest of the file.
	for idx < len(lines) && strings.TrimSpace(lines[idx]) == "" {
		idx++
	}

	var out strings.Builder
	if len(buildLines) > 0 {
		for _, bl := range buildLines {
			out.WriteString(bl)
			out.WriteByte('\n')
		}
		out.WriteByte('\n')
	}
	for _, hl := range headerLines {
		out.WriteString(hl)
		out.WriteByte('\n')
	}
	out.WriteByte('\n')
	for i := idx; i < len(lines); i++ {
		out.WriteString(lines[i])
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	return []byte(out.String())
}
