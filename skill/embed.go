package skill

import "embed"

// FS contains the bundled personal-code-library Gemini agent skill files.
//
//go:embed all:personal-code-library
var FS embed.FS
