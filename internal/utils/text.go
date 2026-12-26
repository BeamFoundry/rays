package utils

import (
	"unicode"
	"unicode/utf8"
)

func Uncapitalize(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	if r == utf8.RuneError && size <= 1 {
		return text
	}
	return string(unicode.ToLower(r)) + text[size:]
}

// LowerCamelCase converts an exported Go identifier into acronym-aware lowerCamelCase
// (e.g., "Name" -> "name", "TxAware" -> "txAware", "TTL" -> "ttl", "L1Only" -> "l1Only",
// "L2" -> "l2", "HTTPServer" -> "httpServer", "URL2" -> "url2").
func LowerCamelCase(text string) string {
	if text == "" {
		return ""
	}
	runes := []rune(text)
	upperCount := 0
	for upperCount < len(runes) && unicode.IsUpper(runes[upperCount]) {
		upperCount++
	}
	if upperCount == 0 {
		return text
	}
	if upperCount == 1 {
		runes[0] = unicode.ToLower(runes[0])
		return string(runes)
	}
	if upperCount == len(runes) {
		for i := range runes {
			runes[i] = unicode.ToLower(runes[i])
		}
		return string(runes)
	}
	// Leading acronym followed by more characters: if followed by a lowercase letter
	// (e.g., "HTTPServer"), keep the last uppercase rune as the start of the next word;
	// otherwise (e.g., "URL2"), lowercase the entire leading acronym.
	limit := upperCount
	if unicode.IsLower(runes[upperCount]) {
		limit = upperCount - 1
	}
	for i := range limit {
		runes[i] = unicode.ToLower(runes[i])
	}
	return string(runes)
}
