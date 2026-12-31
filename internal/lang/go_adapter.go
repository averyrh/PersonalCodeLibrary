package lang

import (
	"context"
	"fmt"

	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/quality"
)

// GoAdapter validates and inspects Go library packages.
type GoAdapter struct{}

// Language returns "go".
func (GoAdapter) Language() string {
	return "go"
}

// CommentPrefix returns "//".
func (GoAdapter) CommentPrefix() string {
	return "//"
}

// Validate delegates Go package validation to quality.ValidateGoPackage.
func (GoAdapter) Validate(ctx context.Context, opts quality.ValidateOptions) (*model.QualityReport, error) {
	return quality.ValidateGoPackage(ctx, opts)
}

// InspectMetadata verifies that dir contains at least one parseable non-test Go file.
func (GoAdapter) InspectMetadata(dir string) error {
	info, err := golang.InspectDir(dir, "")
	if err != nil {
		return err
	}
	if len(info.GoFiles) == 0 {
		return fmt.Errorf("directory %s contains no non-test .go files", dir)
	}
	return nil
}
