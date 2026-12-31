package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// DefaultModulePath is the default Go module path for the personal code library.
	DefaultModulePath = "pcl.local/library"
	configFileName    = "config.json"
)

// Config holds top-level pcl configuration.
type Config struct {
	LibraryRoot string        `json:"library_root"`
	ModulePath  string        `json:"module_path"`
	AutoCommit  bool          `json:"auto_commit"`
	Policy      QualityPolicy `json:"policy"`
}

// QualityPolicy defines thresholds enforced by pcl validate.
type QualityPolicy struct {
	MinCoveragePct    float64 `json:"min_coverage_pct"`
	WarnCyclomatic    int     `json:"warn_cyclomatic"`
	MaxCyclomatic     int     `json:"max_cyclomatic"`
	WarnNestingDepth  int     `json:"warn_nesting_depth"`
	MaxNestingDepth   int     `json:"max_nesting_depth"`
	WarnFuncLines     int     `json:"warn_func_lines"`
	MaxFuncLines      int     `json:"max_func_lines"`
	WarnParamCount    int     `json:"warn_param_count"`
	RequireExamples   bool    `json:"require_examples"`
	RequireDocPercent float64 `json:"require_doc_percent"`
	AllowExternalDeps bool    `json:"allow_external_deps"`
}

// DefaultPolicy returns the default quality policy thresholds.
func DefaultPolicy() QualityPolicy {
	return QualityPolicy{
		MinCoveragePct:    75.0,
		WarnCyclomatic:    10,
		MaxCyclomatic:     15,
		WarnNestingDepth:  3,
		MaxNestingDepth:   4,
		WarnFuncLines:     60,
		MaxFuncLines:      100,
		WarnParamCount:    5,
		RequireExamples:   false,
		RequireDocPercent: 100.0,
		AllowExternalDeps: true,
	}
}

// DefaultConfig returns the default Config rooted at homeDir.
func DefaultConfig(homeDir string) Config {
	return Config{
		LibraryRoot: filepath.Join(homeDir, "library"),
		ModulePath:  DefaultModulePath,
		AutoCommit:  false,
		Policy:      DefaultPolicy(),
	}
}

// ResolveHome determines the pcl home directory using the precedence:
// override > PCL_HOME environment variable > ~/.pcl.
func ResolveHome(override string) (string, error) {
	if override != "" {
		return filepath.Clean(override), nil
	}
	if env := os.Getenv("PCL_HOME"); env != "" {
		return filepath.Clean(env), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(userHome, ".pcl"), nil
}

// ConfigPath returns the path to config.json inside homeDir.
func ConfigPath(homeDir string) string {
	return filepath.Join(homeDir, configFileName)
}

// Load reads config.json from homeDir and merges any missing fields with defaults.
// If config.json does not exist, DefaultConfig(homeDir) is returned with nil error.
func Load(homeDir string) (Config, error) {
	cfg := DefaultConfig(homeDir)
	path := ConfigPath(homeDir)

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}

	def := DefaultConfig(homeDir)
	if cfg.LibraryRoot == "" {
		cfg.LibraryRoot = def.LibraryRoot
	}
	if cfg.ModulePath == "" {
		cfg.ModulePath = def.ModulePath
	}
	return cfg, nil
}

// Save writes cfg to ConfigPath(homeDir) atomically using a temporary file and rename.
func Save(homeDir string, cfg Config) error {
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", homeDir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(homeDir, "config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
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
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}

	target := ConfigPath(homeDir)
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("rename temp config file to %s: %w", target, err)
	}
	cleanup = false
	return nil
}
