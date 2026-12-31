package search

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/avery/personal-code-library/internal/model"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75

	exactTagBonus    = 3.5
	exactSymbolBonus = 3.5

	similarThreshold = 0.15
)

// SearchOptions filters and limits results returned by Search.
type SearchOptions struct {
	Language   string
	Category   string
	Tags       []string
	StdlibOnly bool
	Stability  string
	Limit      int
}

// SearchResult pairs a matched IndexEntry with its relevance score and matched fields.
type SearchResult struct {
	Entry     IndexEntry `json:"entry"`
	Score     float64    `json:"score"`
	MatchedOn []string   `json:"matched_on,omitempty"`
}

type fieldSpec struct {
	name   string
	weight float64
}

var bm25Fields = []fieldSpec{
	{name: "id", weight: 3.0},
	{name: "name", weight: 3.0},
	{name: "tags", weight: 3.0},
	{name: "title", weight: 2.5},
	{name: "key_symbols", weight: 2.5},
	{name: "summary", weight: 1.5},
	{name: "when_to_use", weight: 1.5},
	{name: "symbol_docs", weight: 1.0},
	{name: "invariants", weight: 1.0},
}

type tokenizedDoc struct {
	fields map[string]fieldStats
}

type fieldStats struct {
	tf     map[string]int
	length int
}

// Search ranks entries in idx using weighted multi-field BM25 (k1=1.2, b=0.75)
// plus exact tag and symbol match bonuses. An empty query returns filtered
// entries sorted by UsageCount descending, then ID ascending.
func Search(idx *Index, query string, opts SearchOptions) []SearchResult {
	if idx == nil || len(idx.Entries) == 0 {
		return nil
	}

	trimmed := strings.TrimSpace(query)
	qTokens := Tokenize(trimmed)

	// Empty query: filter and sort by usage count desc, then ID asc.
	if len(qTokens) == 0 {
		var results []SearchResult
		for _, e := range idx.Entries {
			if !matchesFilters(e, opts) {
				continue
			}
			results = append(results, SearchResult{Entry: e})
		}
		sort.Slice(results, func(i, j int) bool {
			if results[i].Entry.UsageCount != results[j].Entry.UsageCount {
				return results[i].Entry.UsageCount > results[j].Entry.UsageCount
			}
			return results[i].Entry.ID < results[j].Entry.ID
		})
		if opts.Limit > 0 && len(results) > opts.Limit {
			results = results[:opts.Limit]
		}
		return results
	}

	rawQueryLower := strings.ToLower(trimmed)
	qTokenSet := make(map[string]struct{}, len(qTokens))
	uniqueQTokens := make([]string, 0, len(qTokens))
	for _, tok := range qTokens {
		if _, seen := qTokenSet[tok]; !seen {
			qTokenSet[tok] = struct{}{}
			uniqueQTokens = append(uniqueQTokens, tok)
		}
	}

	docs, avgLen, df := buildCorpusStats(idx.Entries)
	numDocs := float64(len(idx.Entries))

	var results []SearchResult
	for i, e := range idx.Entries {
		if !matchesFilters(e, opts) {
			continue
		}

		score := 0.0
		matched := make(map[string]struct{})
		doc := docs[i]

		for _, f := range bm25Fields {
			fs := doc.fields[f.name]
			if fs.length == 0 {
				continue
			}
			avg := avgLen[f.name]
			if avg == 0 {
				avg = 1
			}
			fieldDF := df[f.name]

			for _, term := range uniqueQTokens {
				tf := fs.tf[term]
				if tf == 0 {
					continue
				}
				docFreq := float64(fieldDF[term])
				idf := math.Log(1.0 + (numDocs-docFreq+0.5)/(docFreq+0.5))
				tfFloat := float64(tf)
				denom := tfFloat + bm25K1*(1.0-bm25B+bm25B*(float64(fs.length)/avg))
				score += f.weight * idf * (tfFloat * (bm25K1 + 1.0)) / denom
				matched[f.name] = struct{}{}
			}
		}

		// Exact tag match bonus
		if hasExactMatch(e.Tags, rawQueryLower, qTokenSet) {
			score += exactTagBonus
			matched["tags"] = struct{}{}
		}
		// Exact key_symbol match bonus
		if hasExactMatch(e.KeySymbols, rawQueryLower, qTokenSet) {
			score += exactSymbolBonus
			matched["key_symbols"] = struct{}{}
		}

		if score <= 0 {
			continue
		}

		matchedOn := make([]string, 0, len(matched))
		for _, f := range bm25Fields {
			if _, ok := matched[f.name]; ok {
				matchedOn = append(matchedOn, f.name)
			}
		}
		results = append(results, SearchResult{
			Entry:     e,
			Score:     score,
			MatchedOn: matchedOn,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].Entry.UsageCount != results[j].Entry.UsageCount {
			return results[i].Entry.UsageCount > results[j].Entry.UsageCount
		}
		return results[i].Entry.ID < results[j].Entry.ID
	})

	if opts.Limit > 0 && len(results) > opts.Limit {
		results = results[:opts.Limit]
	}
	return results
}

// FindSimilar detects potentially duplicate or overlapping entries for candidate
// by combining normalized BM25 scores with token Jaccard overlap on tags,
// exported symbols, and title. Entries with the same ID as candidate are skipped.
func FindSimilar(idx *Index, candidate model.EntryMeta, limit int) []model.SimilarMatch {
	if idx == nil || len(idx.Entries) == 0 {
		return nil
	}

	candEntry := indexEntryFromMeta(candidate)
	queryParts := []string{candEntry.Name, candEntry.Title, candEntry.Summary}
	queryParts = append(queryParts, candEntry.Tags...)
	queryParts = append(queryParts, candEntry.KeySymbols...)
	query := strings.Join(queryParts, " ")

	bm25Hits := Search(idx, query, SearchOptions{})
	bm25ByID := make(map[string]float64, len(bm25Hits))
	maxBM25 := 0.0
	for _, hit := range bm25Hits {
		if hit.Entry.ID == candidate.ID {
			continue
		}
		bm25ByID[hit.Entry.ID] = hit.Score
		if hit.Score > maxBM25 {
			maxBM25 = hit.Score
		}
	}

	candTags := tokenSet(candEntry.Tags...)
	candSymbols := tokenSet(candEntry.KeySymbols...)
	candTitle := tokenSet(candEntry.Title, candEntry.Name)

	var matches []model.SimilarMatch
	for _, e := range idx.Entries {
		if e.ID == candidate.ID {
			continue
		}

		normBM25 := 0.0
		if maxBM25 > 0 {
			normBM25 = bm25ByID[e.ID] / maxBM25
		}

		tagJaccard, sharedTags := jaccardOverlap(candTags, tokenSet(e.Tags...))
		symJaccard, sharedSyms := jaccardOverlap(candSymbols, tokenSet(e.KeySymbols...))
		titleJaccard, sharedTitle := jaccardOverlap(candTitle, tokenSet(e.Title, e.Name))

		combined := 0.35*normBM25 + 0.25*tagJaccard + 0.20*symJaccard + 0.20*titleJaccard
		if combined < similarThreshold {
			continue
		}

		reason := buildSimilarReason(sharedTags, sharedSyms, sharedTitle, normBM25)
		matches = append(matches, model.SimilarMatch{
			ID:     e.ID,
			Title:  e.Title,
			Score:  math.Round(combined*1000) / 1000,
			Reason: reason,
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].ID < matches[j].ID
	})

	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches
}

func matchesFilters(e IndexEntry, opts SearchOptions) bool {
	if opts.Language != "" && !strings.EqualFold(e.Language, opts.Language) {
		return false
	}
	if opts.Category != "" && !strings.EqualFold(e.Category, opts.Category) {
		return false
	}
	if opts.Stability != "" && !strings.EqualFold(e.Stability, opts.Stability) {
		return false
	}
	if opts.StdlibOnly && !e.StdlibOnly {
		return false
	}
	for _, reqTag := range opts.Tags {
		if !containsFold(e.Tags, reqTag) {
			return false
		}
	}
	return true
}

func containsFold(slice []string, target string) bool {
	for _, item := range slice {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

func hasExactMatch(values []string, rawQueryLower string, qTokenSet map[string]struct{}) bool {
	for _, v := range values {
		vl := strings.ToLower(v)
		if vl == rawQueryLower {
			return true
		}
		if _, ok := qTokenSet[vl]; ok {
			return true
		}
	}
	return false
}

func buildCorpusStats(entries []IndexEntry) ([]tokenizedDoc, map[string]float64, map[string]map[string]int) {
	docs := make([]tokenizedDoc, len(entries))
	totalLen := make(map[string]int, len(bm25Fields))
	df := make(map[string]map[string]int, len(bm25Fields))

	for _, f := range bm25Fields {
		df[f.name] = make(map[string]int)
	}

	for i, e := range entries {
		doc := tokenizedDoc{fields: make(map[string]fieldStats, len(bm25Fields))}
		for _, f := range bm25Fields {
			tokens := Tokenize(entryFieldText(e, f.name))
			tf := make(map[string]int, len(tokens))
			for _, tok := range tokens {
				tf[tok]++
			}
			for tok := range tf {
				df[f.name][tok]++
			}
			doc.fields[f.name] = fieldStats{tf: tf, length: len(tokens)}
			totalLen[f.name] += len(tokens)
		}
		docs[i] = doc
	}

	avgLen := make(map[string]float64, len(bm25Fields))
	n := float64(len(entries))
	for _, f := range bm25Fields {
		if n > 0 {
			avgLen[f.name] = float64(totalLen[f.name]) / n
		}
	}
	return docs, avgLen, df
}

func entryFieldText(e IndexEntry, field string) string {
	switch field {
	case "id":
		return e.ID
	case "name":
		return e.Name
	case "tags":
		return strings.Join(e.Tags, " ")
	case "title":
		return e.Title
	case "key_symbols":
		return strings.Join(e.KeySymbols, " ")
	case "summary":
		return e.Summary
	case "when_to_use":
		return strings.Join(e.WhenToUse, " ")
	case "symbol_docs":
		return strings.Join(e.SymbolDocs, " ")
	case "invariants":
		return strings.Join(e.Invariants, " ")
	default:
		return ""
	}
}

func jaccardOverlap(a, b map[string]struct{}) (float64, []string) {
	if len(a) == 0 || len(b) == 0 {
		return 0, nil
	}
	var shared []string
	for k := range a {
		if _, ok := b[k]; ok {
			shared = append(shared, k)
		}
	}
	if len(shared) == 0 {
		return 0, nil
	}
	sort.Strings(shared)
	union := len(a) + len(b) - len(shared)
	return float64(len(shared)) / float64(union), shared
}

func buildSimilarReason(sharedTags, sharedSyms, sharedTitle []string, normBM25 float64) string {
	var parts []string
	if len(sharedTags) > 0 {
		parts = append(parts, fmt.Sprintf("overlapping tags: %s", strings.Join(limitSlice(sharedTags, 4), ", ")))
	}
	if len(sharedSyms) > 0 {
		parts = append(parts, fmt.Sprintf("overlapping symbols: %s", strings.Join(limitSlice(sharedSyms, 4), ", ")))
	}
	if len(sharedTitle) > 0 {
		parts = append(parts, fmt.Sprintf("similar title terms: %s", strings.Join(limitSlice(sharedTitle, 4), ", ")))
	}
	if len(parts) == 0 && normBM25 > 0 {
		parts = append(parts, "high text similarity")
	}
	return strings.Join(parts, "; ")
}

func limitSlice(s []string, max int) []string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
