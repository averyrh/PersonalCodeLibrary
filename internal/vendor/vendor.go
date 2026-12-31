package vendor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
)

// ManifestFileName is the filename of the vendor manifest written to consumer projects.
const ManifestFileName = ".pcl-manifest.json"

// VendorOptions configures a vendor operation.
type VendorOptions struct {
	LibraryRoot   string
	LibraryModule string
	EntryID       string
	Language      string
	IntoDir       string
	ProjectRoot   string
	PackageName   string
	WithTests     bool
	DryRun        bool
	NoManifest    bool
}

// VendorResult describes the outcome of a vendor operation.
type VendorResult struct {
	EntryID             string                `json:"entry_id"`
	Language            string                `json:"language"`
	Version             string                `json:"version"`
	TargetModule        string                `json:"target_module,omitempty"`
	TargetGoVersion     string                `json:"target_go_version,omitempty"`
	ProjectRoot         string                `json:"project_root"`
	VendoredPackages    []VendoredPackageInfo `json:"vendored_packages"`
	MissingExternalDeps []string              `json:"missing_external_deps,omitempty"`
	Warnings            []string              `json:"warnings,omitempty"`
	DryRun              bool                  `json:"dry_run"`
}

// VendoredPackageInfo summarizes a single vendored package or entry.
type VendoredPackageInfo struct {
	EntryID     string            `json:"entry_id"`
	SourceDir   string            `json:"source_dir"`
	TargetDir   string            `json:"target_dir"`
	PackageName string            `json:"package_name,omitempty"`
	ImportPath  string            `json:"import_path,omitempty"`
	Files       []string          `json:"files"`
	FileHashes  map[string]string `json:"file_hashes"`
}

type loadedEntry struct {
	id   string
	dir  string
	meta *model.EntryMeta
}

type goModInfo struct {
	dir       string
	module    string
	goVersion string
	requires  map[string]string
}

func normalizeLang(lang string) string {
	if lang == "" {
		return "go"
	}
	return strings.ToLower(lang)
}

func entrySourceDir(libraryRoot, lang, id string) string {
	if normalizeLang(lang) == "go" {
		return filepath.Join(libraryRoot, "pkg", filepath.FromSlash(id))
	}
	return filepath.Join(libraryRoot, "lang", lang, filepath.FromSlash(id))
}

func readEntryMeta(dir string) (*model.EntryMeta, error) {
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, err
	}
	var meta model.EntryMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse meta.json in %s: %w", dir, err)
	}
	return &meta, nil
}

func normalizeDepID(dep, libraryModule string) string {
	d := strings.TrimSpace(dep)
	if libraryModule != "" {
		prefix := strings.TrimSuffix(libraryModule, "/") + "/pkg/"
		if strings.HasPrefix(d, prefix) {
			return strings.TrimPrefix(d, prefix)
		}
	}
	return d
}

// Vendor copies a library entry (and for Go, its transitive intra-library
// dependencies) into opts.IntoDir, rewriting package names and import paths,
// injecting provenance headers, and updating .pcl-manifest.json.
func Vendor(opts VendorOptions) (*VendorResult, error) {
	if opts.LibraryRoot == "" {
		return nil, fmt.Errorf("library root is required")
	}
	if opts.EntryID == "" {
		return nil, fmt.Errorf("entry id is required")
	}
	if err := model.ValidateID(opts.EntryID); err != nil {
		return nil, err
	}
	if opts.IntoDir == "" {
		return nil, fmt.Errorf("target directory is required")
	}

	lang := normalizeLang(opts.Language)
	absInto, err := filepath.Abs(opts.IntoDir)
	if err != nil {
		return nil, fmt.Errorf("resolve target directory: %w", err)
	}

	projectRoot := opts.ProjectRoot
	if projectRoot == "" {
		projectRoot = absInto
	}
	absProject, err := filepath.Abs(projectRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve project root: %w", err)
	}

	if lang == "go" {
		return vendorGo(opts, absInto, absProject)
	}
	return vendorNonGo(opts, lang, absInto, absProject)
}

func vendorGo(opts VendorOptions, absInto, absProject string) (*VendorResult, error) {
	// Detect target go.mod by walking upward from ProjectRoot (or IntoDir).
	modInfo, _ := findGoMod(absProject)
	if modInfo == nil {
		modInfo, _ = findGoMod(absInto)
	}
	if modInfo != nil && opts.ProjectRoot == "" {
		absProject = modInfo.dir
	}

	closure, err := resolveGoClosure(opts.LibraryRoot, opts.LibraryModule, opts.EntryID)
	if err != nil {
		return nil, err
	}

	rootEntry := closure[len(closure)-1]
	result := &VendorResult{
		EntryID:     rootEntry.id,
		Language:    "go",
		Version:     rootEntry.meta.Version,
		ProjectRoot: absProject,
		DryRun:      opts.DryRun,
	}
	if modInfo != nil {
		result.TargetModule = modInfo.module
		result.TargetGoVersion = modInfo.goVersion
	}

	// Check Go version compatibility.
	if modInfo != nil && modInfo.goVersion != "" && rootEntry.meta.Go != nil && rootEntry.meta.Go.MinGoVersion != "" {
		if compareGoVersion(modInfo.goVersion, rootEntry.meta.Go.MinGoVersion) < 0 {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("target go version %s is older than %s min_go_version %s",
					modInfo.goVersion, rootEntry.id, rootEntry.meta.Go.MinGoVersion))
		}
	}

	// Compute destination directories & package names.
	baseCounts := make(map[string]int, len(closure))
	for _, e := range closure {
		baseCounts[path.Base(e.id)]++
	}

	type pkgPlan struct {
		entry      *loadedEntry
		targetDir  string
		pkgName    string
		importPath string
	}
	plans := make([]pkgPlan, 0, len(closure))
	importMap := make(map[string]string)

	for _, e := range closure {
		targetDir := absInto
		if len(closure) > 1 {
			base := path.Base(e.id)
			if baseCounts[base] > 1 {
				targetDir = filepath.Join(absInto, filepath.FromSlash(e.id))
			} else {
				targetDir = filepath.Join(absInto, base)
			}
		}

		pkgName := ""
		if e.meta.Go != nil {
			pkgName = e.meta.Go.PackageName
		}
		if pkgName == "" {
			pkgName = path.Base(e.id)
		}
		if e.id == rootEntry.id && opts.PackageName != "" {
			pkgName = strings.TrimSuffix(opts.PackageName, "_test")
		}

		impPath := computeImportPath(result.TargetModule, absProject, targetDir)
		plans = append(plans, pkgPlan{
			entry:      e,
			targetDir:  targetDir,
			pkgName:    pkgName,
			importPath: impPath,
		})

		if opts.LibraryModule != "" {
			oldImp := strings.TrimSuffix(opts.LibraryModule, "/") + "/pkg/" + e.id
			importMap[oldImp] = impPath
		}
		if e.meta.Go != nil && e.meta.Go.ImportPath != "" {
			importMap[e.meta.Go.ImportPath] = impPath
		}
	}

	// Check external dependencies against target go.mod.
	missingSet := make(map[string]struct{})
	for _, p := range plans {
		if p.entry.meta.Go == nil {
			continue
		}
		for _, ext := range p.entry.meta.Go.ExternalDeps {
			if modInfo == nil || !hasRequire(modInfo.requires, ext) {
				missingSet[ext] = struct{}{}
			}
		}
	}
	for dep := range missingSet {
		result.MissingExternalDeps = append(result.MissingExternalDeps, dep)
	}
	sort.Strings(result.MissingExternalDeps)

	now := time.Now().UTC().Format(time.RFC3339)
	var manifest *model.VendorManifest
	if !opts.DryRun && !opts.NoManifest {
		manifest, err = loadManifest(absProject, opts.LibraryModule)
		if err != nil {
			return nil, err
		}
	}

	for _, p := range plans {
		sourceHash := p.entry.meta.Quality.ContentHash
		if sourceHash == "" {
			sourceHash, err = computeDirHash(p.entry.dir)
			if err != nil {
				return nil, err
			}
		}
		headerLines := []string{
			"// Code vendored from Personal Code Library (pcl).",
			fmt.Sprintf("// Entry: %s@%s (%s)", p.entry.id, p.entry.meta.Version, shortHash(sourceHash)),
			"// Policy: editable-local-copy (check updates with `pcl diff` / `pcl sync`)",
		}

		entries, err := os.ReadDir(p.entry.dir)
		if err != nil {
			return nil, fmt.Errorf("read entry dir %s: %w", p.entry.dir, err)
		}

		info := VendoredPackageInfo{
			EntryID:     p.entry.id,
			SourceDir:   p.entry.dir,
			TargetDir:   p.targetDir,
			PackageName: p.pkgName,
			ImportPath:  p.importPath,
			FileHashes:  make(map[string]string),
		}

		if !opts.DryRun {
			if err := os.MkdirAll(p.targetDir, 0o755); err != nil {
				return nil, fmt.Errorf("create target dir %s: %w", p.targetDir, err)
			}
		}

		for _, de := range entries {
			if de.IsDir() {
				continue
			}
			name := de.Name()
			if !strings.HasSuffix(name, ".go") {
				continue
			}
			if strings.HasSuffix(name, "_test.go") && !opts.WithTests {
				continue
			}

			srcPath := filepath.Join(p.entry.dir, name)
			srcBytes, err := os.ReadFile(srcPath)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", srcPath, err)
			}

			rewritten, err := golang.RewriteFile(name, srcBytes, golang.RewriteOptions{
				NewPackageName: p.pkgName,
				ImportMap:      importMap,
				HeaderLines:    headerLines,
			})
			if err != nil {
				return nil, fmt.Errorf("rewrite %s: %w", srcPath, err)
			}

			if !opts.DryRun {
				dstPath := filepath.Join(p.targetDir, name)
				if err := os.WriteFile(dstPath, rewritten, 0o644); err != nil {
					return nil, fmt.Errorf("write %s: %w", dstPath, err)
				}
			}
			info.Files = append(info.Files, name)
			info.FileHashes[name] = sha256Hex(rewritten)
		}
		sort.Strings(info.Files)
		result.VendoredPackages = append(result.VendoredPackages, info)

		if manifest != nil {
			relTarget := relativeSlashPath(absProject, p.targetDir)
			manifest.Entries[p.entry.id] = model.VendoredEntry{
				EntryID:          p.entry.id,
				Language:         "go",
				Version:          p.entry.meta.Version,
				TargetDir:        relTarget,
				TargetPackage:    p.pkgName,
				TargetImportPath: p.importPath,
				SourceHash:       sourceHash,
				VendoredAt:       now,
				WithTests:        opts.WithTests,
				FileHashes:       info.FileHashes,
			}
		}
	}

	if manifest != nil {
		if err := saveManifest(absProject, manifest); err != nil {
			return nil, err
		}
	}

	return result, nil
}

func vendorNonGo(opts VendorOptions, lang, absInto, absProject string) (*VendorResult, error) {
	srcDir := entrySourceDir(opts.LibraryRoot, lang, opts.EntryID)
	meta, err := readEntryMeta(srcDir)
	if err != nil {
		return nil, fmt.Errorf("read entry %s (%s): %w", opts.EntryID, lang, err)
	}

	sourceHash := meta.Quality.ContentHash
	if sourceHash == "" {
		sourceHash, err = computeDirHash(srcDir)
		if err != nil {
			return nil, err
		}
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return nil, fmt.Errorf("read entry dir %s: %w", srcDir, err)
	}

	info := VendoredPackageInfo{
		EntryID:    opts.EntryID,
		SourceDir:  srcDir,
		TargetDir:  absInto,
		FileHashes: make(map[string]string),
	}

	if !opts.DryRun {
		if err := os.MkdirAll(absInto, 0o755); err != nil {
			return nil, fmt.Errorf("create target dir %s: %w", absInto, err)
		}
	}

	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if name == "meta.json" || name == "README.md" {
			continue
		}
		srcPath := filepath.Join(srcDir, name)
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", srcPath, err)
		}

		prefix := commentPrefixForFile(name)
		header := fmt.Sprintf(
			"%s Code vendored from Personal Code Library (pcl).\n%s Entry: %s@%s (%s)\n%s Policy: editable-local-copy (check updates with `pcl diff` / `pcl sync`)\n\n",
			prefix, prefix, opts.EntryID, meta.Version, shortHash(sourceHash), prefix,
		)
		content := append([]byte(header), data...)

		if !opts.DryRun {
			dstPath := filepath.Join(absInto, name)
			if err := os.WriteFile(dstPath, content, 0o644); err != nil {
				return nil, fmt.Errorf("write %s: %w", dstPath, err)
			}
		}
		info.Files = append(info.Files, name)
		info.FileHashes[name] = sha256Hex(content)
	}
	sort.Strings(info.Files)

	if !opts.DryRun && !opts.NoManifest {
		manifest, err := loadManifest(absProject, opts.LibraryModule)
		if err != nil {
			return nil, err
		}
		manifest.Entries[opts.EntryID] = model.VendoredEntry{
			EntryID:    opts.EntryID,
			Language:   lang,
			Version:    meta.Version,
			TargetDir:  relativeSlashPath(absProject, absInto),
			SourceHash: sourceHash,
			VendoredAt: time.Now().UTC().Format(time.RFC3339),
			WithTests:  opts.WithTests,
			FileHashes: info.FileHashes,
		}
		if err := saveManifest(absProject, manifest); err != nil {
			return nil, err
		}
	}

	return &VendorResult{
		EntryID:          opts.EntryID,
		Language:         lang,
		Version:          meta.Version,
		ProjectRoot:      absProject,
		VendoredPackages: []VendoredPackageInfo{info},
		DryRun:           opts.DryRun,
	}, nil
}

func commentPrefixForFile(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".js", ".ts", ".jsx", ".tsx", ".rs", ".c", ".h", ".cc", ".cpp", ".java", ".kt", ".swift", ".cs", ".go":
		return "//"
	case ".sql", ".lua", ".hs":
		return "--"
	default:
		return "#"
	}
}

func resolveGoClosure(libraryRoot, libraryModule, rootID string) ([]*loadedEntry, error) {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int)
	var ordered []*loadedEntry

	var dfs func(id string) error
	dfs = func(id string) error {
		switch state[id] {
		case visiting:
			return fmt.Errorf("cyclic internal dependency detected involving %q", id)
		case visited:
			return nil
		}
		state[id] = visiting

		dir := entrySourceDir(libraryRoot, "go", id)
		meta, err := readEntryMeta(dir)
		if err != nil {
			return fmt.Errorf("load library entry %q: %w", id, err)
		}
		if meta.Go != nil {
			deps := make([]string, 0, len(meta.Go.InternalDeps))
			for _, rawDep := range meta.Go.InternalDeps {
				deps = append(deps, normalizeDepID(rawDep, libraryModule))
			}
			sort.Strings(deps)
			for _, depID := range deps {
				if err := dfs(depID); err != nil {
					return err
				}
			}
		}

		state[id] = visited
		ordered = append(ordered, &loadedEntry{id: id, dir: dir, meta: meta})
		return nil
	}

	if err := dfs(rootID); err != nil {
		return nil, err
	}
	return ordered, nil
}

func findGoMod(startDir string) (*goModInfo, error) {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return nil, err
	}
	for {
		candidate := filepath.Join(dir, "go.mod")
		data, err := os.ReadFile(candidate)
		if err == nil {
			return parseGoMod(dir, string(data)), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, os.ErrNotExist
		}
		dir = parent
	}
}

func parseGoMod(dir, content string) *goModInfo {
	info := &goModInfo{
		dir:      dir,
		requires: make(map[string]string),
	}
	inRequire := false
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		if inRequire {
			if line == ")" {
				inRequire = false
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				info.requires[fields[0]] = fields[1]
			}
			continue
		}
		fields := strings.Fields(line)
		switch fields[0] {
		case "module":
			if len(fields) >= 2 {
				info.module = fields[1]
			}
		case "go":
			if len(fields) >= 2 {
				info.goVersion = fields[1]
			}
		case "require":
			if len(fields) >= 2 && fields[1] == "(" {
				inRequire = true
			} else if len(fields) >= 3 {
				info.requires[fields[1]] = fields[2]
			}
		}
	}
	return info
}

func hasRequire(reqs map[string]string, pkg string) bool {
	if _, ok := reqs[pkg]; ok {
		return true
	}
	for mod := range reqs {
		if pkg == mod || strings.HasPrefix(pkg, mod+"/") {
			return true
		}
	}
	return false
}

func compareGoVersion(a, b string) int {
	pa := parseGoMajorMinor(a)
	pb := parseGoMajorMinor(b)
	if pa[0] != pb[0] {
		if pa[0] < pb[0] {
			return -1
		}
		return 1
	}
	if pa[1] != pb[1] {
		if pa[1] < pb[1] {
			return -1
		}
		return 1
	}
	return 0
}

func parseGoMajorMinor(v string) [2]int {
	parts := strings.Split(strings.TrimPrefix(v, "go"), ".")
	var out [2]int
	if len(parts) >= 1 {
		out[0], _ = strconv.Atoi(parts[0])
	}
	if len(parts) >= 2 {
		out[1], _ = strconv.Atoi(parts[1])
	}
	return out
}

func computeImportPath(targetModule, projectRoot, targetDir string) string {
	rel := relativeSlashPath(projectRoot, targetDir)
	if targetModule == "" {
		return rel
	}
	if rel == "." || rel == "" {
		return targetModule
	}
	return path.Join(targetModule, rel)
}

func relativeSlashPath(base, target string) string {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return filepath.ToSlash(target)
	}
	return filepath.ToSlash(rel)
}

func shortHash(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func computeDirHash(dir string) (string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == "meta.json" || name == "README.md" {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)

	h := sha256.New()
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func loadManifest(projectRoot, libraryModule string) (*model.VendorManifest, error) {
	manifestPath := filepath.Join(projectRoot, ManifestFileName)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &model.VendorManifest{
				SchemaVersion: model.SchemaVersion,
				LibraryModule: libraryModule,
				Entries:       make(map[string]model.VendoredEntry),
			}, nil
		}
		return nil, fmt.Errorf("read manifest %s: %w", manifestPath, err)
	}
	var m model.VendorManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", manifestPath, err)
	}
	if m.Entries == nil {
		m.Entries = make(map[string]model.VendoredEntry)
	}
	if m.LibraryModule == "" {
		m.LibraryModule = libraryModule
	}
	return &m, nil
}

func saveManifest(projectRoot string, m *model.VendorManifest) error {
	if err := os.MkdirAll(projectRoot, 0o755); err != nil {
		return fmt.Errorf("create project root %s: %w", projectRoot, err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(projectRoot, ".pcl-manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp manifest: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp manifest: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp manifest: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp manifest: %w", err)
	}

	target := filepath.Join(projectRoot, ManifestFileName)
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("rename temp manifest to %s: %w", target, err)
	}
	cleanup = false
	return nil
}
