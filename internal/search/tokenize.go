package search

import (
	"strings"
	"unicode"
)

var stopWords = map[string]struct{}{
	"all": {}, "also": {}, "an": {}, "and": {}, "any": {}, "are": {}, "as": {}, "at": {},
	"be": {}, "been": {}, "being": {}, "but": {}, "by": {},
	"can": {}, "could": {},
	"do": {}, "does": {},
	"each": {},
	"for":  {}, "from": {},
	"had": {}, "has": {}, "have": {}, "he": {}, "her": {}, "his": {}, "how": {},
	"if": {}, "in": {}, "into": {}, "is": {}, "it": {}, "its": {},
	"just": {},
	"may":  {}, "me": {}, "more": {}, "most": {}, "my": {},
	"no": {}, "nor": {}, "not": {},
	"of": {}, "off": {}, "on": {}, "only": {}, "onto": {}, "or": {}, "our": {}, "out": {}, "over": {},
	"she": {}, "should": {}, "so": {}, "some": {}, "such": {},
	"than": {}, "that": {}, "the": {}, "their": {}, "them": {}, "then": {}, "there": {},
	"these": {}, "they": {}, "this": {}, "those": {}, "to": {},
	"under": {}, "up": {}, "use": {}, "used": {}, "using": {},
	"very": {},
	"was":  {}, "we": {}, "were": {}, "what": {}, "when": {}, "where": {}, "which": {}, "who": {},
	"will": {}, "with": {}, "would": {},
	"you": {}, "your": {},
}

// Tokenize splits text on camelCase, PascalCase, snake_case, kebab-case,
// slashes, dots, and non-alphanumeric separators, lowercases the resulting
// tokens, and removes short English stop-words while preserving meaningful
// programming identifiers.
func Tokenize(text string) []string {
	if text == "" {
		return nil
	}

	raw := splitRawTokens(text)
	tokens := make([]string, 0, len(raw))
	for _, r := range raw {
		tok := strings.ToLower(r)
		if len(tok) < 2 {
			continue
		}
		if _, isStop := stopWords[tok]; isStop {
			continue
		}
		tokens = append(tokens, tok)
	}
	return tokens
}

// splitRawTokens splits text into alphanumeric word segments, respecting
// camelCase, PascalCase, and acronym boundaries (e.g., "HTTPServer" -> "HTTP", "Server").
func splitRawTokens(text string) []string {
	runes := []rune(text)
	var out []string
	start := -1

	flush := func(end int) {
		if start >= 0 && end > start {
			out = append(out, string(runes[start:end]))
		}
		start = -1
	}

	for i, r := range runes {
		if !isIdentChar(r) {
			flush(i)
			continue
		}

		if start < 0 {
			start = i
			continue
		}

		prev := runes[i-1]
		// Boundary: lowercase/digit followed by uppercase (camelCase, v2API)
		if (unicode.IsLower(prev) || unicode.IsDigit(prev)) && unicode.IsUpper(r) {
			flush(i)
			start = i
			continue
		}

		// Boundary: acronym followed by capitalized word (HTTPServer -> HTTP | Server)
		if unicode.IsUpper(prev) && unicode.IsUpper(r) && i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
			flush(i)
			start = i
		}
	}
	flush(len(runes))

	return out
}

func isIdentChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// tokenSet returns the deduplicated set of tokens from the given strings.
func tokenSet(parts ...string) map[string]struct{} {
	set := make(map[string]struct{})
	for _, p := range parts {
		for _, tok := range Tokenize(p) {
			set[tok] = struct{}{}
		}
	}
	return set
}
