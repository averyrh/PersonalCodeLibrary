package seed_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/quality"
	"github.com/avery/personal-code-library/internal/seed"
)

func TestAllSeedsPassQualityValidation(t *testing.T) {
	libRoot := t.TempDir()
	libMod := config.DefaultModulePath

	if err := os.WriteFile(filepath.Join(libRoot, "go.mod"), []byte("module "+libMod+"\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	ids, err := seed.InstallInto(libRoot, libMod)
	if err != nil {
		t.Fatalf("InstallInto failed: %v", err)
	}
	if len(ids) == 0 {
		t.Fatal("expected at least one embedded seed package")
	}

	policy := config.DefaultPolicy()
	for _, id := range ids {
		id := id
		t.Run(id, func(t *testing.T) {
			pkgDir := filepath.Join(libRoot, "pkg", filepath.FromSlash(id))
			metaBytes, err := os.ReadFile(filepath.Join(pkgDir, "meta.json"))
			if err != nil {
				t.Fatalf("read meta.json: %v", err)
			}
			var meta model.EntryMeta
			if err := json.Unmarshal(metaBytes, &meta); err != nil {
				t.Fatalf("parse meta.json: %v", err)
			}

			parts := strings.Split(id, "/")
			report, err := quality.ValidateGoPackage(context.Background(), quality.ValidateOptions{
				Dir:           pkgDir,
				Category:      parts[0],
				Name:          parts[1],
				LibraryRoot:   libRoot,
				LibraryModule: libMod,
				Policy:        policy,
				Meta:          &meta,
			})
			if err != nil {
				t.Fatalf("ValidateGoPackage(%s) error: %v", id, err)
			}
			if !report.Passed || len(report.Errors) > 0 {
				t.Fatalf("seed %s failed validation (cov=%.1f%%, doc=%.1f%%):\nerrors: %+v\nwarnings: %+v",
					id, report.Metrics.CoveragePct, report.Metrics.DocCoveragePct, report.Errors, report.Warnings)
			}
			t.Logf("seed %s PASSED (cov=%.1f%%, doc=%.1f%%, maxCC=%d, maxDepth=%d, maxLines=%d, race=%v)",
				id, report.Metrics.CoveragePct, report.Metrics.DocCoveragePct,
				report.Metrics.MaxCyclomatic, report.Metrics.MaxNestingDepth,
				report.Metrics.MaxFuncLines, report.Metrics.RaceChecked)
		})
	}
}
