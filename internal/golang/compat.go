package golang

import (
	"fmt"
	"sort"
	"strings"

	"github.com/avery/personal-code-library/internal/model"
)

// APIDiff summarizes exported API changes between two versions of a Go package.
type APIDiff struct {
	Breaking        []string `json:"breaking,omitempty"`
	Added           []string `json:"added,omitempty"`
	RecommendedBump string   `json:"recommended_bump"`
}

func symbolKey(sym model.ExportedSymbol) string {
	if sym.Receiver != "" {
		return sym.Receiver + "." + sym.Name
	}
	return sym.Name
}

func normalizeSignature(sig string) string {
	return strings.Join(strings.Fields(sig), " ")
}

// DiffAPI compares oldSyms and newSyms and classifies breaking removals/changes,
// additions, and the recommended semantic version bump (major, minor, or patch).
func DiffAPI(oldSyms, newSyms []model.ExportedSymbol) APIDiff {
	oldMap := make(map[string]model.ExportedSymbol, len(oldSyms))
	for _, s := range oldSyms {
		oldMap[symbolKey(s)] = s
	}
	newMap := make(map[string]model.ExportedSymbol, len(newSyms))
	for _, s := range newSyms {
		newMap[symbolKey(s)] = s
	}

	var diff APIDiff
	for key, oldSym := range oldMap {
		newSym, ok := newMap[key]
		if !ok {
			diff.Breaking = append(diff.Breaking, fmt.Sprintf("removed %s %s", oldSym.Kind, key))
			continue
		}
		if oldSym.Kind != newSym.Kind {
			diff.Breaking = append(diff.Breaking, fmt.Sprintf("changed kind of %s: %s -> %s", key, oldSym.Kind, newSym.Kind))
			continue
		}
		if normalizeSignature(oldSym.Signature) != normalizeSignature(newSym.Signature) {
			diff.Breaking = append(diff.Breaking, fmt.Sprintf("changed signature of %s: %s -> %s", key, oldSym.Signature, newSym.Signature))
		}
	}

	for key, newSym := range newMap {
		if _, ok := oldMap[key]; !ok {
			diff.Added = append(diff.Added, fmt.Sprintf("added %s %s", newSym.Kind, key))
		}
	}

	sort.Strings(diff.Breaking)
	sort.Strings(diff.Added)

	switch {
	case len(diff.Breaking) > 0:
		diff.RecommendedBump = "major"
	case len(diff.Added) > 0:
		diff.RecommendedBump = "minor"
	default:
		diff.RecommendedBump = "patch"
	}
	return diff
}
