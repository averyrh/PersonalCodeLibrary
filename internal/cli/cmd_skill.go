package cli

import (
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/avery/personal-code-library/skill"
)

func (a *app) cmdInstallSkill(args []string) error {
	fs := flag.NewFlagSet("install-skill", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	global := fs.Bool("global", false, "Install to ~/.gemini/config/skills/personal-code-library")
	workspace := fs.Bool("workspace", false, "Install to ./.agents/skills/personal-code-library")
	target := fs.String("target", "", "Install to custom target directory")
	force := fs.Bool("force", false, "Overwrite existing files")
	dryRun := fs.Bool("dry-run", false, "Preview files without writing")

	norm := normalizeArgs(args, map[string]bool{
		"global":    true,
		"workspace": true,
		"force":     true,
		"dry-run":   true,
	})
	if err := fs.Parse(norm); err != nil {
		return err
	}

	destDir, err := resolveSkillTarget(*global, *workspace, *target)
	if err != nil {
		return err
	}

	const embedRoot = "personal-code-library"
	var installed []string

	err = iofs.WalkDir(skill.FS, embedRoot, func(embedPath string, d iofs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(embedPath, embedRoot+"/")
		if rel == embedPath || rel == "" {
			rel = path.Base(embedPath)
		}
		dstPath := filepath.Join(destDir, filepath.FromSlash(rel))

		if !*force {
			if _, statErr := os.Stat(dstPath); statErr == nil {
				return fmt.Errorf("file %s already exists (use --force to overwrite)", dstPath)
			}
		}

		if !*dryRun {
			data, err := skill.FS.ReadFile(embedPath)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(dstPath, data, 0o644); err != nil {
				return err
			}
		}
		installed = append(installed, rel)
		return nil
	})
	if err != nil {
		return err
	}

	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"target":  destDir,
			"dry_run": *dryRun,
			"files":   installed,
		})
	}
	action := "Installed"
	if *dryRun {
		action = "Dry-run install"
	}
	_, _ = fmt.Fprintf(a.stdout, "%s skill (%d file(s)) to %s\n", action, len(installed), destDir)
	return nil
}

func resolveSkillTarget(global, workspace bool, target string) (string, error) {
	if target != "" {
		return filepath.Abs(target)
	}
	if workspace {
		return filepath.Abs(filepath.Join(".agents", "skills", "personal-code-library"))
	}
	// Default to --global if neither --workspace nor --target was provided.
	_ = global
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".gemini", "config", "skills", "personal-code-library"), nil
}
