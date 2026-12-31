package vendor

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"

	"github.com/avery/personal-code-library/internal/model"
)

// DiffEntry reports the drift status of a vendored entry compared to the local
// project copy and the current library version.
type DiffEntry struct {
	EntryID         string   `json:"entry_id"`
	Language        string   `json:"language"`
	TargetDir       string   `json:"target_dir"`
	VendoredVersion string   `json:"vendored_version"`
	LibraryVersion  string   `json:"library_version,omitempty"`
	Status          string   `json:"status"`
	Message         string   `json:"message"`
	ModifiedFiles   []string `json:"modified_files,omitempty"`
}

// SyncResult reports the outcome of syncing a single vendored entry.
type SyncResult struct {
	EntryID      string   `json:"entry_id"`
	Status       string   `json:"status"`
	OldVersion   string   `json:"old_version,omitempty"`
	NewVersion   string   `json:"new_version,omitempty"`
	Message      string   `json:"message"`
	UpdatedFiles []string `json:"updated_files,omitempty"`
}

// DiffProject compares all entries recorded in .pcl-manifest.json against
// on-disk file hashes and current library metadata/hashes.
func DiffProject(libraryRoot, projectRoot string) ([]DiffEntry, error) {
	manifest, err := loadManifest(projectRoot, "")
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(manifest.Entries))
	for id := range manifest.Entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	diffs := make([]DiffEntry, 0, len(ids))
	for _, id := range ids {
		ve := manifest.Entries[id]
		lang := normalizeLang(ve.Language)
		targetDir := resolveTargetDir(projectRoot, ve.TargetDir)

		modified := detectModifiedFiles(targetDir, ve.FileHashes)
		entry := DiffEntry{
			EntryID:         ve.EntryID,
			Language:        lang,
			TargetDir:       ve.TargetDir,
			VendoredVersion: ve.Version,
			ModifiedFiles:   modified,
		}

		libDir := entrySourceDir(libraryRoot, lang, ve.EntryID)
		libMeta, err := readEntryMeta(libDir)
		if err != nil {
			entry.Status = "missing-in-library"
			entry.Message = fmt.Sprintf("entry %s not found in library", ve.EntryID)
			diffs = append(diffs, entry)
			continue
		}

		entry.LibraryVersion = libMeta.Version
		libHash := libMeta.Quality.ContentHash
		if libHash == "" {
			libHash, err = computeDirHash(libDir)
			if err != nil {
				return nil, fmt.Errorf("hash library entry %s: %w", ve.EntryID, err)
			}
		}

		upstreamChanged := ve.SourceHash != libHash || ve.Version != libMeta.Version
		localModified := len(modified) > 0

		switch {
		case upstreamChanged && localModified:
			entry.Status = "diverged"
			entry.Message = fmt.Sprintf("upstream %s -> %s and %d local file(s) modified", ve.Version, libMeta.Version, len(modified))
		case upstreamChanged:
			entry.Status = "upstream-available"
			entry.Message = fmt.Sprintf("upstream update available: %s -> %s", ve.Version, libMeta.Version)
		case localModified:
			entry.Status = "locally-modified"
			entry.Message = fmt.Sprintf("%d local file(s) modified since vendoring", len(modified))
		default:
			entry.Status = "up-to-date"
			entry.Message = fmt.Sprintf("matches library %s@%s", ve.EntryID, ve.Version)
		}
		diffs = append(diffs, entry)
	}
	return diffs, nil
}

// SyncProject updates vendored entries from the library. When entryID is
// non-empty, only that entry is synced. Locally modified or diverged entries
// are refused unless force is true.
func SyncProject(libraryRoot, libraryModule, projectRoot, entryID string, force bool) ([]SyncResult, error) {
	manifest, err := loadManifest(projectRoot, libraryModule)
	if err != nil {
		return nil, err
	}
	if libraryModule == "" {
		libraryModule = manifest.LibraryModule
	}

	diffs, err := DiffProject(libraryRoot, projectRoot)
	if err != nil {
		return nil, err
	}

	results := make([]SyncResult, 0, len(diffs))
	found := false
	for _, d := range diffs {
		if entryID != "" && d.EntryID != entryID {
			continue
		}
		found = true
		ve := manifest.Entries[d.EntryID]

		switch d.Status {
		case "missing-in-library":
			results = append(results, SyncResult{
				EntryID:    d.EntryID,
				Status:     "missing-in-library",
				OldVersion: d.VendoredVersion,
				Message:    d.Message,
			})
		case "up-to-date":
			results = append(results, SyncResult{
				EntryID:    d.EntryID,
				Status:     "up-to-date",
				OldVersion: d.VendoredVersion,
				NewVersion: d.LibraryVersion,
				Message:    d.Message,
			})
		case "locally-modified", "diverged":
			if !force {
				results = append(results, SyncResult{
					EntryID:    d.EntryID,
					Status:     d.Status,
					OldVersion: d.VendoredVersion,
					NewVersion: d.LibraryVersion,
					Message:    fmt.Sprintf("refused to overwrite locally modified files (%v); re-run with --force", d.ModifiedFiles),
				})
				continue
			}
			res, err := revendorEntry(libraryRoot, libraryModule, projectRoot, ve)
			if err != nil {
				return nil, err
			}
			results = append(results, res)
		case "upstream-available":
			res, err := revendorEntry(libraryRoot, libraryModule, projectRoot, ve)
			if err != nil {
				return nil, err
			}
			results = append(results, res)
		}
	}

	if entryID != "" && !found {
		return nil, fmt.Errorf("entry %q is not listed in %s", entryID, ManifestFileName)
	}
	return results, nil
}

func revendorEntry(libraryRoot, libraryModule, projectRoot string, ve model.VendoredEntry) (SyncResult, error) {
	targetDir := resolveTargetDir(projectRoot, ve.TargetDir)
	intoDir := targetDir
	if normalizeLang(ve.Language) == "go" {
		if closure, err := resolveGoClosure(libraryRoot, libraryModule, ve.EntryID); err == nil && len(closure) > 1 {
			base := path.Base(ve.EntryID)
			baseCounts := make(map[string]int, len(closure))
			for _, e := range closure {
				baseCounts[path.Base(e.id)]++
			}
			if baseCounts[base] > 1 {
				intoDir = filepath.Dir(filepath.Dir(targetDir))
			} else {
				intoDir = filepath.Dir(targetDir)
			}
		}
	}
	vres, err := Vendor(VendorOptions{
		LibraryRoot:   libraryRoot,
		LibraryModule: libraryModule,
		EntryID:       ve.EntryID,
		Language:      ve.Language,
		IntoDir:       intoDir,
		ProjectRoot:   projectRoot,
		PackageName:   ve.TargetPackage,
		WithTests:     ve.WithTests,
	})
	if err != nil {
		return SyncResult{}, err
	}
	var updatedFiles []string
	for _, vp := range vres.VendoredPackages {
		if vp.EntryID == ve.EntryID {
			updatedFiles = append(updatedFiles, vp.Files...)
		}
	}
	sort.Strings(updatedFiles)
	return SyncResult{
		EntryID:      ve.EntryID,
		Status:       "updated",
		OldVersion:   ve.Version,
		NewVersion:   vres.Version,
		Message:      fmt.Sprintf("updated %s from %s to %s", ve.EntryID, ve.Version, vres.Version),
		UpdatedFiles: updatedFiles,
	}, nil
}

func resolveTargetDir(projectRoot, relOrAbs string) string {
	native := filepath.FromSlash(relOrAbs)
	if filepath.IsAbs(native) {
		return native
	}
	return filepath.Join(projectRoot, native)
}

func detectModifiedFiles(targetDir string, fileHashes map[string]string) []string {
	var modified []string
	for rel, expected := range fileHashes {
		p := filepath.Join(targetDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(p)
		if err != nil || sha256Hex(data) != expected {
			modified = append(modified, rel)
		}
	}
	sort.Strings(modified)
	return modified
}
