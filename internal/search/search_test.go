package search

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/avery/personal-code-library/internal/model"
)

func TestTokenize(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "empty",
			in:   "",
			want: nil,
		},
		{
			name: "camelCase and PascalCase",
			in:   "parseJSONResponse WithRetryPolicy",
			want: []string{"parse", "json", "response", "retry", "policy"},
		},
		{
			name: "snake_case and kebab-case",
			in:   "http_client rate-limiter",
			want: []string{"http", "client", "rate", "limiter"},
		},
		{
			name: "slashes and dots",
			in:   "net/http.DefaultClient pkg/retry/backoff.go",
			want: []string{"net", "http", "default", "client", "pkg", "retry", "backoff", "go"},
		},
		{
			name: "acronyms and digits",
			in:   "HTTPServer getURLPath v2API sha256Hash",
			want: []string{"http", "server", "get", "url", "path", "v2", "api", "sha256", "hash"},
		},
		{
			name: "stop words dropped but short identifiers kept",
			in:   "a fast io and db id helper for the go fs kv store",
			want: []string{"fast", "io", "db", "id", "helper", "go", "fs", "kv", "store"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Tokenize(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Tokenize(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestBuildIndexSaveAndLoad(t *testing.T) {
	root := t.TempDir()

	writeMeta := func(relDir string, meta model.EntryMeta) {
		t.Helper()
		dir := filepath.Join(root, relDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		data, err := json.MarshalIndent(meta, "", "  ")
		if err != nil {
			t.Fatalf("marshal meta: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o644); err != nil {
			t.Fatalf("write meta.json: %v", err)
		}
	}

	writeMeta(filepath.Join("pkg", "resilience", "retry"), model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            "resilience/retry",
		Language:      "go",
		Category:      "resilience",
		Name:          "retry",
		Version:       "1.2.0",
		Title:         "Retry with Backoff",
		Summary:       "Retries transient failures with exponential backoff and jitter.",
		Tags:          []string{"retry", "backoff"},
		Stability:     "stable",
		Go: &model.GoMeta{
			StdlibOnly: true,
			ExportedSymbols: []model.ExportedSymbol{
				{Name: "Do", Signature: "func Do(fn func() error) error", Doc: "Do runs fn until it succeeds."},
			},
		},
		Quality:    model.QualitySummary{ContentHash: "abc123"},
		Provenance: model.Provenance{UsageCount: 7},
	})

	writeMeta(filepath.Join("pkg", "collections", "lru"), model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            "collections/lru",
		Language:      "go",
		Category:      "collections",
		Name:          "lru",
		Version:       "0.3.0",
		Title:         "LRU Cache",
		Summary:       "Thread-safe generic LRU cache.",
		Tags:          []string{"cache", "lru"},
		Stability:     "beta",
		Go: &model.GoMeta{
			StdlibOnly:   false,
			ExternalDeps: []string{"golang.org/x/sync"},
		},
		Provenance: model.Provenance{UsageCount: 2},
	})

	writeMeta(filepath.Join("lang", "ts", "http", "fetcher"), model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            "http/fetcher",
		Language:      "ts",
		Category:      "http",
		Name:          "fetcher",
		Version:       "1.0.0",
		Title:         "Typed Fetch Wrapper",
		Summary:       "Typed fetch wrapper with timeout.",
		Stability:     "stable",
	})

	// Draft entry must be skipped.
	writeMeta(filepath.Join("pkg", "_drafts", "wip"), model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            "_drafts/wip",
		Language:      "go",
		Category:      "_drafts",
		Name:          "wip",
		Version:       "0.0.1",
		Title:         "Work in progress",
		Summary:       "Should be ignored.",
		Stability:     "experimental",
	})

	idx, err := BuildIndex(root, "github.com/example/pcl")
	if err != nil {
		t.Fatalf("BuildIndex error: %v", err)
	}
	if idx.TotalEntries != 3 || len(idx.Entries) != 3 {
		t.Fatalf("TotalEntries = %d (len %d), want 3", idx.TotalEntries, len(idx.Entries))
	}
	if idx.ModulePath != "github.com/example/pcl" {
		t.Fatalf("ModulePath = %q, want %q", idx.ModulePath, "github.com/example/pcl")
	}

	// Verify deterministic sort order: Language asc, then ID asc.
	wantOrder := []string{"collections/lru", "resilience/retry", "http/fetcher"}
	for i, wantID := range wantOrder {
		if idx.Entries[i].ID != wantID {
			t.Fatalf("Entries[%d].ID = %q, want %q", i, idx.Entries[i].ID, wantID)
		}
	}

	// Verify atomic save & reload.
	if err := SaveIndex(root, idx); err != nil {
		t.Fatalf("SaveIndex error: %v", err)
	}
	dirEntries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir error: %v", err)
	}
	for _, de := range dirEntries {
		if strings.HasSuffix(de.Name(), ".tmp") {
			t.Fatalf("leftover temp file found: %s", de.Name())
		}
	}

	loaded, err := LoadIndex(root)
	if err != nil {
		t.Fatalf("LoadIndex error: %v", err)
	}
	if loaded.TotalEntries != idx.TotalEntries || !reflect.DeepEqual(loaded.Entries, idx.Entries) {
		t.Fatalf("loaded index mismatch:\ngot:  %+v\nwant: %+v", loaded.Entries, idx.Entries)
	}

	if err := SaveIndex(root, nil); err == nil {
		t.Fatalf("SaveIndex(nil) expected error")
	}
	if _, err := LoadIndex(filepath.Join(root, "missing")); err == nil {
		t.Fatalf("LoadIndex(missing) expected error")
	}
}

func TestFormatCompactLine(t *testing.T) {
	stdlibEntry := IndexEntry{
		ID:         "resilience/retry",
		Language:   "go",
		Version:    "1.2.3",
		Summary:    "Exponential backoff retry",
		StdlibOnly: true,
		KeySymbols: []string{"Do", "DoWithValue", "Policy", "Backoff", "Jitter"},
	}
	got := FormatCompactLine(stdlibEntry)
	want := "resilience/retry (v1.2.3) [go, stdlib] — Exponential backoff retry | Do, DoWithValue, Policy, Backoff"
	if got != want {
		t.Fatalf("FormatCompactLine(stdlib) =\n%q\nwant:\n%q", got, want)
	}

	extEntry := IndexEntry{
		ID:           "http/client",
		Language:     "go",
		Version:      "v0.4.0",
		Summary:      "HTTP client wrapper",
		StdlibOnly:   false,
		ExternalDeps: []string{"dep/a", "dep/b"},
	}
	gotExt := FormatCompactLine(extEntry)
	wantExt := "http/client (v0.4.0) [go, 2 ext] — HTTP client wrapper"
	if gotExt != wantExt {
		t.Fatalf("FormatCompactLine(ext) =\n%q\nwant:\n%q", gotExt, wantExt)
	}
}

func sampleIndex() *Index {
	return &Index{
		SchemaVersion: model.SchemaVersion,
		TotalEntries:  4,
		Entries: []IndexEntry{
			{
				ID:         "resilience/retry",
				Language:   "go",
				Category:   "resilience",
				Name:       "retry",
				Version:    "1.0.0",
				Title:      "Retry Policy with Backoff",
				Summary:    "Retries transient errors with exponential backoff.",
				WhenToUse:  []string{"transient network errors", "flaky HTTP calls"},
				Tags:       []string{"retry", "backoff", "resilience"},
				Stability:  "stable",
				StdlibOnly: true,
				KeySymbols: []string{"Do", "RetryPolicy", "ExponentialBackoff"},
				SymbolDocs: []string{"Do retries fn until nil or context cancelled."},
				Invariants: []string{"always respects context cancellation"},
				UsageCount: 12,
			},
			{
				ID:         "resilience/breaker",
				Language:   "go",
				Category:   "resilience",
				Name:       "breaker",
				Version:    "1.0.0",
				Title:      "Circuit Breaker",
				Summary:    "Stops cascading failures after repeated errors.",
				Tags:       []string{"circuit-breaker", "resilience"},
				Stability:  "stable",
				StdlibOnly: true,
				KeySymbols: []string{"Breaker", "Allow"},
				SymbolDocs: []string{"Mentioned alongside retry in some callers."},
				UsageCount: 5,
			},
			{
				ID:           "collections/lru",
				Language:     "go",
				Category:     "collections",
				Name:         "lru",
				Version:      "0.5.0",
				Title:        "Generic LRU Cache",
				Summary:      "Bounded least-recently-used cache.",
				Tags:         []string{"cache", "lru", "generic"},
				Stability:    "beta",
				StdlibOnly:   false,
				ExternalDeps: []string{"golang.org/x/sync"},
				KeySymbols:   []string{"Cache", "NewCache"},
				UsageCount:   20,
			},
			{
				ID:         "http/fetcher",
				Language:   "ts",
				Category:   "http",
				Name:       "fetcher",
				Version:    "1.1.0",
				Title:      "Typed Fetch with Retry",
				Summary:    "TypeScript fetch wrapper with simple retry.",
				Tags:       []string{"http", "fetch", "retry"},
				Stability:  "stable",
				StdlibOnly: true,
				KeySymbols: []string{"fetchJSON"},
				UsageCount: 8,
			},
		},
	}
}

func TestSearchRankingAndFilters(t *testing.T) {
	idx := sampleIndex()

	// BM25 ranking: resilience/retry should beat breaker (doc-only mention) and fetcher.
	hits := Search(idx, "retry", SearchOptions{})
	if len(hits) == 0 {
		t.Fatalf("expected hits for query 'retry'")
	}
	if hits[0].Entry.ID != "resilience/retry" {
		t.Fatalf("top hit = %q, want %q (all: %+v)", hits[0].Entry.ID, "resilience/retry", hits)
	}
	if hits[0].Score <= hits[1].Score {
		t.Fatalf("expected top score (%f) > second score (%f)", hits[0].Score, hits[1].Score)
	}
	if len(hits[0].MatchedOn) == 0 {
		t.Fatalf("expected MatchedOn to be populated")
	}

	// Exact symbol match bonus.
	symHits := Search(idx, "RetryPolicy", SearchOptions{})
	if len(symHits) == 0 || symHits[0].Entry.ID != "resilience/retry" {
		t.Fatalf("symbol query top hit = %+v, want resilience/retry", symHits)
	}

	// Empty query sorted by UsageCount desc, then ID asc.
	all := Search(idx, "", SearchOptions{})
	wantAll := []string{"collections/lru", "resilience/retry", "http/fetcher", "resilience/breaker"}
	if len(all) != len(wantAll) {
		t.Fatalf("len(all) = %d, want %d", len(all), len(wantAll))
	}
	for i, id := range wantAll {
		if all[i].Entry.ID != id {
			t.Fatalf("all[%d].ID = %q, want %q", i, all[i].Entry.ID, id)
		}
	}

	// Filter combinations.
	filtered := Search(idx, "", SearchOptions{
		Language:   "go",
		Category:   "resilience",
		Tags:       []string{"resilience", "backoff"},
		StdlibOnly: true,
		Stability:  "stable",
		Limit:      1,
	})
	if len(filtered) != 1 || filtered[0].Entry.ID != "resilience/retry" {
		t.Fatalf("filtered = %+v, want [resilience/retry]", filtered)
	}

	nonStdlib := Search(idx, "", SearchOptions{StdlibOnly: true})
	for _, r := range nonStdlib {
		if !r.Entry.StdlibOnly {
			t.Fatalf("StdlibOnly filter leaked %q", r.Entry.ID)
		}
	}

	// Nil / empty / no-match.
	if res := Search(nil, "retry", SearchOptions{}); res != nil {
		t.Fatalf("Search(nil) = %v, want nil", res)
	}
	if res := Search(idx, "nonexistentxyzzy", SearchOptions{}); len(res) != 0 {
		t.Fatalf("expected 0 hits, got %d", len(res))
	}
}

func TestFindSimilar(t *testing.T) {
	idx := sampleIndex()

	candidate := model.EntryMeta{
		ID:       "resilience/retry2",
		Language: "go",
		Category: "resilience",
		Name:     "retry2",
		Title:    "Retry Helper with Backoff",
		Summary:  "Retries failed operations with exponential backoff.",
		Tags:     []string{"retry", "backoff", "resilience"},
		Go: &model.GoMeta{
			ExportedSymbols: []model.ExportedSymbol{
				{Name: "Do"},
				{Name: "RetryPolicy"},
			},
		},
	}

	matches := FindSimilar(idx, candidate, 3)
	if len(matches) == 0 {
		t.Fatalf("expected similar matches for duplicate candidate")
	}
	if matches[0].ID != "resilience/retry" {
		t.Fatalf("top similar = %q, want %q", matches[0].ID, "resilience/retry")
	}
	if matches[0].Reason == "" {
		t.Fatalf("expected non-empty Reason")
	}

	// Candidate with identical ID must skip itself.
	sameID := candidate
	sameID.ID = "resilience/retry"
	selfMatches := FindSimilar(idx, sameID, 5)
	for _, m := range selfMatches {
		if m.ID == "resilience/retry" {
			t.Fatalf("FindSimilar must skip candidate's own ID")
		}
	}

	// Unrelated candidate should not match.
	unrelated := model.EntryMeta{
		ID:       "crypto/ed25519",
		Language: "go",
		Category: "crypto",
		Name:     "ed25519",
		Title:    "Ed25519 Signature Verification",
		Summary:  "Verifies detached cryptographic signatures.",
		Tags:     []string{"crypto", "signature", "ed25519"},
		Go: &model.GoMeta{
			ExportedSymbols: []model.ExportedSymbol{
				{Name: "VerifySignature"},
			},
		},
	}
	if got := FindSimilar(idx, unrelated, 5); len(got) != 0 {
		t.Fatalf("expected 0 matches for unrelated candidate, got %+v", got)
	}
}
