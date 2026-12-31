package lang

import (
	"context"
	"sort"
	"strings"

	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/quality"
)

// Adapter defines language-specific validation and metadata inspection hooks.
type Adapter interface {
	Language() string
	CommentPrefix() string
	Validate(ctx context.Context, opts quality.ValidateOptions) (*model.QualityReport, error)
	InspectMetadata(dir string) error
}

// Registry maps normalized language names to their Adapter implementations.
type Registry struct {
	adapters map[string]Adapter
}

// NewRegistry returns an empty Adapter registry.
func NewRegistry() *Registry {
	return &Registry{
		adapters: make(map[string]Adapter),
	}
}

// Register adds or replaces an adapter in the registry under its normalized language name.
func (r *Registry) Register(a Adapter) {
	if a == nil {
		return
	}
	r.adapters[strings.ToLower(strings.TrimSpace(a.Language()))] = a
}

// Get retrieves the adapter for lang (case-insensitive).
func (r *Registry) Get(lang string) (Adapter, bool) {
	a, ok := r.adapters[strings.ToLower(strings.TrimSpace(lang))]
	return a, ok
}

// Languages returns the sorted list of registered language names.
func (r *Registry) Languages() []string {
	names := make([]string, 0, len(r.adapters))
	for name := range r.adapters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DefaultRegistry returns a registry pre-populated with the Go adapter and
// generic adapters for common languages.
func DefaultRegistry() *Registry {
	reg := NewRegistry()
	reg.Register(GoAdapter{})
	generics := []struct {
		lang    string
		comment string
		exts    []string
	}{
		{lang: "python", comment: "#", exts: []string{".py"}},
		{lang: "typescript", comment: "//", exts: []string{".ts", ".tsx"}},
		{lang: "javascript", comment: "//", exts: []string{".js", ".jsx", ".mjs", ".cjs"}},
		{lang: "sql", comment: "--", exts: []string{".sql"}},
		{lang: "shell", comment: "#", exts: []string{".sh", ".bash", ".zsh"}},
		{lang: "rust", comment: "//", exts: []string{".rs"}},
	}
	for _, g := range generics {
		reg.Register(NewGenericAdapter(g.lang, g.comment, g.exts...))
	}
	return reg
}
