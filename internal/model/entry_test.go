package model

import (
	"encoding/json"
	"testing"
)

func TestValidateSegment(t *testing.T) {
	valid := []string{"a", "0", "resilience", "retry", "slicesx", "http-client", "v2_alpha"}
	for _, s := range valid {
		if err := ValidateSegment(s); err != nil {
			t.Errorf("ValidateSegment(%q) unexpected error: %v", s, err)
		}
	}

	invalid := []string{
		"",
		"_leading",
		".hidden",
		"-leading",
		"UpperCase",
		"has space",
		"a/b",
		`a\b`,
		"..",
		"a..b",
		"foo/bar",
	}
	for _, s := range invalid {
		if err := ValidateSegment(s); err == nil {
			t.Errorf("ValidateSegment(%q) expected error, got nil", s)
		}
	}
}

func TestValidateID(t *testing.T) {
	valid := []string{"resilience/retry", "slicesx/chunk", "http-util/client_v2", "0/1"}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) unexpected error: %v", id, err)
		}
	}

	invalid := []string{
		"",
		"onlyone",
		"a/b/c",
		"../secret",
		"cat/../name",
		`cat\name`,
		"Cat/name",
		"cat/_name",
		"cat/.name",
		"/name",
		"cat/",
	}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Errorf("ValidateID(%q) expected error, got nil", id)
		}
	}
}

func TestParseSemVer(t *testing.T) {
	cases := []struct {
		in            string
		major, minor  int
		patch         int
		expectFailure bool
	}{
		{"0.0.0", 0, 0, 0, false},
		{"1.2.3", 1, 2, 3, false},
		{"v2.10.4", 2, 10, 4, false},
		{"", 0, 0, 0, true},
		{"1.2", 0, 0, 0, true},
		{"1.2.3.4", 0, 0, 0, true},
		{"1..3", 0, 0, 0, true},
		{"1.-2.3", 0, 0, 0, true},
		{"1.2.3-alpha", 0, 0, 0, true},
		{"abc", 0, 0, 0, true},
	}

	for _, tc := range cases {
		maj, min, pat, err := ParseSemVer(tc.in)
		if tc.expectFailure {
			if err == nil {
				t.Errorf("ParseSemVer(%q) expected error, got %d.%d.%d", tc.in, maj, min, pat)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseSemVer(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if maj != tc.major || min != tc.minor || pat != tc.patch {
			t.Errorf("ParseSemVer(%q) = %d.%d.%d, want %d.%d.%d", tc.in, maj, min, pat, tc.major, tc.minor, tc.patch)
		}
	}
}

func TestBumpSemVer(t *testing.T) {
	cases := []struct {
		version string
		bump    string
		want    string
		wantErr bool
	}{
		{"1.2.3", "patch", "1.2.4", false},
		{"1.2.3", "minor", "1.3.0", false},
		{"1.2.3", "major", "2.0.0", false},
		{"v0.1.9", "patch", "0.1.10", false},
		{"1.2.3", "invalid", "", true},
		{"bad", "patch", "", true},
	}

	for _, tc := range cases {
		got, err := BumpSemVer(tc.version, tc.bump)
		if tc.wantErr {
			if err == nil {
				t.Errorf("BumpSemVer(%q, %q) expected error, got %q", tc.version, tc.bump, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("BumpSemVer(%q, %q) unexpected error: %v", tc.version, tc.bump, err)
			continue
		}
		if got != tc.want {
			t.Errorf("BumpSemVer(%q, %q) = %q, want %q", tc.version, tc.bump, got, tc.want)
		}
	}
}

func TestEntryMetaJSONRoundTrip(t *testing.T) {
	orig := EntryMeta{
		SchemaVersion: SchemaVersion,
		ID:            "resilience/retry",
		Language:      "go",
		Category:      "resilience",
		Name:          "retry",
		Version:       "1.0.0",
		Title:         "Retry with exponential backoff",
		Summary:       "Retries transient errors with jitter.",
		WhenToUse:     []string{"transient network errors"},
		WhenNotToUse:  []string{"permanent validation errors"},
		Tags:          []string{"retry", "backoff"},
		Stability:     "stable",
		Invariants:    []string{"respects context cancellation"},
		Go: &GoMeta{
			PackageName:  "retry",
			ImportPath:   "pcl.local/library/pkg/resilience/retry",
			MinGoVersion: "1.24",
			StdlibOnly:   true,
			ExternalDeps: []string{},
			InternalDeps: []string{},
			ExportedSymbols: []ExportedSymbol{
				{
					Kind:      "func",
					Name:      "Do",
					Signature: "func Do[T any](ctx context.Context, fn func() (T, error)) (T, error)",
					Doc:       "Do executes fn with retries.",
					File:      "retry.go",
					Line:      10,
				},
			},
		},
		Quality: QualitySummary{
			ValidatedAt:     "2026-01-01T00:00:00Z",
			GofmtClean:      true,
			GoVetClean:      true,
			TestsPassed:     true,
			CoveragePct:     95.0,
			DocCoveragePct:  100.0,
			MaxCyclomatic:   5,
			MaxNestingDepth: 2,
			MaxFuncLines:    30,
			ContentHash:     "abc123",
		},
		Provenance: Provenance{
			CreatedAt:     "2026-01-01T00:00:00Z",
			UpdatedAt:     "2026-01-01T00:00:00Z",
			OriginProject: "seed",
			UsageCount:    1,
		},
	}

	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got EntryMeta
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.ID != orig.ID || got.Go == nil || got.Go.PackageName != "retry" || len(got.Go.ExportedSymbols) != 1 {
		t.Fatalf("Round-trip mismatch: got %+v", got)
	}
}
