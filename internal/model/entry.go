package model

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SchemaVersion is the current metadata and manifest schema version.
const SchemaVersion = 1

var segmentRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// EntryMeta holds metadata for a single library entry.
type EntryMeta struct {
	SchemaVersion int            `json:"schema_version"`
	ID            string         `json:"id"`
	Language      string         `json:"language"`
	Category      string         `json:"category"`
	Name          string         `json:"name"`
	Version       string         `json:"version"`
	Title         string         `json:"title"`
	Summary       string         `json:"summary"`
	WhenToUse     []string       `json:"when_to_use,omitempty"`
	WhenNotToUse  []string       `json:"when_not_to_use,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	Stability     string         `json:"stability"`
	Invariants    []string       `json:"invariants,omitempty"`
	Go            *GoMeta        `json:"go,omitempty"`
	Quality       QualitySummary `json:"quality"`
	Provenance    Provenance     `json:"provenance"`
}

// GoMeta holds Go-specific metadata for a library package.
type GoMeta struct {
	PackageName     string           `json:"package_name"`
	ImportPath      string           `json:"import_path"`
	MinGoVersion    string           `json:"min_go_version"`
	StdlibOnly      bool             `json:"stdlib_only"`
	ExternalDeps    []string         `json:"external_deps"`
	InternalDeps    []string         `json:"internal_deps"`
	ExportedSymbols []ExportedSymbol `json:"exported_symbols,omitempty"`
}

// ExportedSymbol describes an exported Go declaration in a library package.
type ExportedSymbol struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Receiver  string `json:"receiver,omitempty"`
	Signature string `json:"signature"`
	Doc       string `json:"doc,omitempty"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

// QualitySummary captures the latest validation metrics for an entry.
type QualitySummary struct {
	ValidatedAt     string  `json:"validated_at,omitempty"`
	GofmtClean      bool    `json:"gofmt_clean"`
	GoVetClean      bool    `json:"go_vet_clean"`
	TestsPassed     bool    `json:"tests_passed"`
	RaceChecked     bool    `json:"race_checked"`
	CoveragePct     float64 `json:"coverage_pct"`
	DocCoveragePct  float64 `json:"doc_coverage_pct"`
	MaxCyclomatic   int     `json:"max_cyclomatic"`
	MaxNestingDepth int     `json:"max_nesting_depth"`
	MaxFuncLines    int     `json:"max_func_lines"`
	ContentHash     string  `json:"content_hash,omitempty"`
}

// QualityFinding represents a single error or warning produced during validation.
type QualityFinding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Symbol   string `json:"symbol,omitempty"`
	Message  string `json:"message"`
	Hint     string `json:"hint,omitempty"`
}

// SimilarMatch represents an existing library entry that overlaps with a candidate.
type SimilarMatch struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

// QualityReport is the complete result of validating a library package.
type QualityReport struct {
	Passed         bool             `json:"passed"`
	Errors         []QualityFinding `json:"errors"`
	Warnings       []QualityFinding `json:"warnings"`
	Info           []string         `json:"info,omitempty"`
	Metrics        QualitySummary   `json:"metrics"`
	SimilarEntries []SimilarMatch   `json:"similar_entries,omitempty"`
}

// Provenance tracks the origin and usage history of an entry.
type Provenance struct {
	CreatedAt     string `json:"created_at,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	OriginProject string `json:"origin_project,omitempty"`
	UsageCount    int    `json:"usage_count"`
}

// VendorManifest tracks library entries vendored into a consumer project.
type VendorManifest struct {
	SchemaVersion int                      `json:"schema_version"`
	LibraryModule string                   `json:"library_module"`
	Entries       map[string]VendoredEntry `json:"entries"`
}

// VendoredEntry records metadata and file hashes for one vendored entry.
type VendoredEntry struct {
	EntryID          string            `json:"entry_id"`
	Language         string            `json:"language"`
	Version          string            `json:"version"`
	TargetDir        string            `json:"target_dir"`
	TargetPackage    string            `json:"target_package"`
	TargetImportPath string            `json:"target_import_path"`
	SourceHash       string            `json:"source_hash"`
	VendoredAt       string            `json:"vendored_at"`
	WithTests        bool              `json:"with_tests"`
	FileHashes       map[string]string `json:"file_hashes"`
}

// ValidateSegment checks that a category or entry name segment matches
// ^[a-z0-9][a-z0-9_-]*$ and does not contain path separators or traversal.
func ValidateSegment(s string) error {
	if s == "" {
		return fmt.Errorf("segment must not be empty")
	}
	if strings.Contains(s, "..") || strings.Contains(s, "/") || strings.Contains(s, `\`) {
		return fmt.Errorf("invalid segment %q: must not contain path separators or '..'", s)
	}
	if !segmentRegexp.MatchString(s) {
		return fmt.Errorf("invalid segment %q: must match ^[a-z0-9][a-z0-9_-]*$", s)
	}
	return nil
}

// ValidateID checks that id has the form <category>/<name> with valid segments.
func ValidateID(id string) error {
	if id == "" {
		return fmt.Errorf("entry id must not be empty")
	}
	if strings.Contains(id, `\`) || strings.Contains(id, "..") {
		return fmt.Errorf("invalid entry id %q: must use forward slashes and no '..'", id)
	}
	parts := strings.Split(id, "/")
	if len(parts) != 2 {
		return fmt.Errorf("invalid entry id %q: expected <category>/<name>", id)
	}
	if err := ValidateSegment(parts[0]); err != nil {
		return fmt.Errorf("invalid category in entry id %q: %w", id, err)
	}
	if err := ValidateSegment(parts[1]); err != nil {
		return fmt.Errorf("invalid name in entry id %q: %w", id, err)
	}
	return nil
}

// ParseSemVer parses a semantic version string (with optional leading 'v')
// in strict major.minor.patch form.
func ParseSemVer(v string) (int, int, int, error) {
	trimmed := strings.TrimPrefix(v, "v")
	parts := strings.Split(trimmed, ".")
	if len(parts) != 3 {
		return 0, 0, 0, fmt.Errorf("invalid semver %q: expected major.minor.patch", v)
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return 0, 0, 0, fmt.Errorf("invalid semver %q: empty component", v)
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return 0, 0, 0, fmt.Errorf("invalid semver %q: component %q must be a non-negative integer", v, part)
		}
		nums[i] = n
	}
	return nums[0], nums[1], nums[2], nil
}

// BumpSemVer increments a semantic version string by "major", "minor", or "patch".
// The returned string does not include a leading 'v'.
func BumpSemVer(v, bump string) (string, error) {
	major, minor, patch, err := ParseSemVer(v)
	if err != nil {
		return "", err
	}
	switch bump {
	case "major":
		return fmt.Sprintf("%d.0.0", major+1), nil
	case "minor":
		return fmt.Sprintf("%d.%d.0", major, minor+1), nil
	case "patch":
		return fmt.Sprintf("%d.%d.%d", major, minor, patch+1), nil
	default:
		return "", fmt.Errorf("invalid bump %q: expected major, minor, or patch", bump)
	}
}
