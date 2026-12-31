package seed

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// FS contains the bundled gold-standard seed packages for new pcl libraries.
//
//go:embed packages
var FS embed.FS

// ListSeedIDs returns the sorted list of embedded seed entry IDs
// (for example, ["resilience/retry", "slicesx/chunk"]).
func ListSeedIDs() []string {
	var ids []string
	_ = fs.WalkDir(FS, "packages", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if path.Base(p) != "meta.json" {
			return nil
		}
		rel := strings.TrimPrefix(path.Dir(p), "packages/")
		if rel != "" && rel != "packages" {
			ids = append(ids, rel)
		}
		return nil
	})
	sort.Strings(ids)
	return ids
}

// InstallInto copies every embedded seed package into <libraryRoot>/pkg/<id>
// and rewrites each package's meta.json go.import_path to <libraryModule>/pkg/<id>.
// It returns the sorted list of installed entry IDs.
func InstallInto(libraryRoot, libraryModule string) ([]string, error) {
	ids := ListSeedIDs()
	mod := strings.TrimRight(libraryModule, "/")

	for _, id := range ids {
		embedRoot := path.Join("packages", id)
		targetRoot := filepath.Join(libraryRoot, "pkg", filepath.FromSlash(id))
		if err := os.MkdirAll(targetRoot, 0o755); err != nil {
			return nil, fmt.Errorf("create seed dir %s: %w", id, err)
		}

		entries, err := fs.ReadDir(FS, embedRoot)
		if err != nil {
			return nil, fmt.Errorf("read embedded seed %s: %w", id, err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			srcPath := path.Join(embedRoot, entry.Name())
			data, err := FS.ReadFile(srcPath)
			if err != nil {
				return nil, fmt.Errorf("read embedded file %s: %w", srcPath, err)
			}
			if entry.Name() == "meta.json" {
				data, err = rewriteMetaImportPath(data, path.Join(mod, "pkg", id))
				if err != nil {
					return nil, fmt.Errorf("rewrite meta.json for %s: %w", id, err)
				}
			}
			dstPath := filepath.Join(targetRoot, entry.Name())
			if err := os.WriteFile(dstPath, data, 0o644); err != nil {
				return nil, fmt.Errorf("write seed file %s: %w", dstPath, err)
			}
		}
	}
	return ids, nil
}

func rewriteMetaImportPath(data []byte, importPath string) ([]byte, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	goMeta, ok := raw["go"].(map[string]any)
	if !ok {
		goMeta = map[string]any{}
		raw["go"] = goMeta
	}
	goMeta["import_path"] = importPath

	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
