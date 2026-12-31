package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// GitAvailable reports whether the git executable is available on PATH.
func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func isGitRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// GitInit initializes a Git repository in dir if git is available and dir is
// not already inside a repository.
func GitInit(ctx context.Context, dir string) error {
	if !GitAvailable() {
		return nil
	}
	if isGitRepo(dir) {
		return nil
	}
	if _, err := runGit(ctx, dir, "init"); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	return nil
}

// GitCommitAll stages all changes and commits them with msg if git is available
// and there are staged changes. It returns (false, nil) if git is unavailable,
// dir is not a repository, or the working tree has nothing to commit.
func GitCommitAll(ctx context.Context, dir, msg string) (bool, error) {
	if !GitAvailable() || !isGitRepo(dir) {
		return false, nil
	}
	if _, err := runGit(ctx, dir, "add", "-A"); err != nil {
		return false, fmt.Errorf("git add: %w", err)
	}
	status, err := GitStatus(ctx, dir)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(status) == "" {
		return false, nil
	}
	if _, err := runGit(ctx, dir, "commit", "-m", msg); err != nil {
		return false, fmt.Errorf("git commit: %w", err)
	}
	return true, nil
}

// GitStatus returns the porcelain status output for the repository in dir.
// It returns ("", nil) when git is unavailable or dir is not a repository.
func GitStatus(ctx context.Context, dir string) (string, error) {
	if !GitAvailable() || !isGitRepo(dir) {
		return "", nil
	}
	out, err := runGit(ctx, dir, "status", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("git status: %w", err)
	}
	return out, nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail != "" {
			return "", fmt.Errorf("%w: %s", err, detail)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		return "", err
	}
	return stdout.String(), nil
}
