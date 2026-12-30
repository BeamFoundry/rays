package config

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/util"
)

const utf8BOM = "\xEF\xBB\xBF"

// parseProperties parses UTF-8 Java .properties content into ordered Entry[string, string] items.
// Supports # and ! comments, = / : / whitespace key-value separators, trailing backslash line
// continuations, standard Java escapes (\t, \n, \r, \f, \\, \=, \:, \ , \uXXXX), and canonicalizes
// non-word and Java-escaped key segments (including escaped literal brackets \[ and \] and
// backslashes \\) into bracketed Rays path syntax ([...]). Values are kept verbatim with no
// parse-time ${...} interpolation.
func parseProperties(data []byte) ([]KeyValueEntry[string, string], error) {
	text := strings.TrimPrefix(string(data), utf8BOM)
	lines := joinLogicalLines(text)

	entries := make([]KeyValueEntry[string, string], 0, len(lines))
	for _, line := range lines {
		entry, err := parsePropertyLine(line)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func isPropWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\f'
}

func trimLeadingPropWhitespace(s string) string {
	i := 0
	for i < len(s) && isPropWhitespace(s[i]) {
		i++
	}
	return s[i:]
}

func hasOddTrailingBackslashes(s string) bool {
	count := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		count++
	}
	return count%2 == 1
}

func splitPhysicalLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\r':
			lines = append(lines, text[start:i])
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			start = i + 1
		case '\n':
			lines = append(lines, text[start:i])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func joinLogicalLines(text string) []string {
	physical := splitPhysicalLines(text)
	var logical []string

	for i := 0; i < len(physical); i++ {
		line := trimLeadingPropWhitespace(physical[i])
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		var b bytes.Buffer
		for {
			if !hasOddTrailingBackslashes(line) {
				b.WriteString(line)
				break
			}
			b.WriteString(line[:len(line)-1])
			if i+1 >= len(physical) {
				break
			}
			i++
			line = trimLeadingPropWhitespace(physical[i])
		}
		logical = append(logical, b.String())
	}
	return logical
}

func parseHexRune4(s string, start int) (rune, error) {
	if start+4 > len(s) {
		return 0, fmt.Errorf("incomplete unicode escape %q", s[start-2:])
	}
	hexStr := s[start : start+4]
	code, parseErr := strconv.ParseUint(hexStr, 16, 16)
	if parseErr != nil {
		return 0, fmt.Errorf("invalid unicode escape \\u%s: %w", hexStr, parseErr)
	}
	return rune(code), nil
}

func decodePropertyEscape(s string, backslashIdx int) (r rune, nextIdx int, err error) {
	ch := s[backslashIdx+1]
	switch ch {
	case 't':
		return '\t', backslashIdx + 2, nil
	case 'n':
		return '\n', backslashIdx + 2, nil
	case 'r':
		return '\r', backslashIdx + 2, nil
	case 'f':
		return '\f', backslashIdx + 2, nil
	case 'u':
		r1, parseErr := parseHexRune4(s, backslashIdx+2)
		if parseErr != nil {
			return 0, 0, parseErr
		}
		next := backslashIdx + 6
		if r1 >= 0xD800 && r1 <= 0xDBFF && next+6 <= len(s) && s[next] == '\\' && s[next+1] == 'u' {
			if r2, err2 := parseHexRune4(s, next+2); err2 == nil && r2 >= 0xDC00 && r2 <= 0xDFFF {
				return utf16.DecodeRune(r1, r2), next + 6, nil
			}
		}
		return r1, next, nil
	default:
		decoded, size := utf8.DecodeRuneInString(s[backslashIdx+1:])
		return decoded, backslashIdx + 1 + size, nil
	}
}

func isWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func parsePropertyLine(line string) (KeyValueEntry[string, string], error) {
	var keyOut bytes.Buffer
	var curSeg bytes.Buffer
	curNeedsBracket := false
	inBracket := false

	flushSeg := func() {
		if curNeedsBracket {
			keyOut.WriteByte('[')
			keyOut.WriteString(curSeg.String())
			keyOut.WriteByte(']')
		} else {
			keyOut.WriteString(curSeg.String())
		}
		curSeg.Reset()
		curNeedsBracket = false
	}

	i := 0
	for i < len(line) {
		ch := line[i]
		if !inBracket && (ch == '=' || ch == ':' || isPropWhitespace(ch)) {
			break
		}
		if ch == '\\' {
			decoded, nextIdx, err := decodePropertyEscape(line, i)
			if err != nil {
				return nil, err
			}
			if !inBracket && !isWordRune(decoded) {
				curNeedsBracket = true
			}
			writeBracketEscapedRune(&curSeg, decoded)
			i = nextIdx
			continue
		}
		if ch == '.' && !inBracket {
			flushSeg()
			keyOut.WriteByte('.')
			i++
			continue
		}
		if ch == '[' && !inBracket {
			if curNeedsBracket {
				flushSeg()
			}
			inBracket = true
			curSeg.WriteByte(ch)
			i++
			continue
		}
		if ch == ']' && inBracket {
			inBracket = false
			curSeg.WriteByte(ch)
			i++
			continue
		}
		if !inBracket && ch != ']' && !isWordByte(ch) {
			curNeedsBracket = true
		}
		curSeg.WriteByte(ch)
		i++
	}
	flushSeg()

	// Skip whitespace after key, then optional '=' or ':' separator and trailing whitespace.
	for i < len(line) && isPropWhitespace(line[i]) {
		i++
	}
	if i < len(line) && (line[i] == '=' || line[i] == ':') {
		i++
		for i < len(line) && isPropWhitespace(line[i]) {
			i++
		}
	}

	var valOut bytes.Buffer
	for i < len(line) {
		if line[i] == '\\' {
			decoded, nextIdx, err := decodePropertyEscape(line, i)
			if err != nil {
				return nil, err
			}
			valOut.WriteRune(decoded)
			i = nextIdx
			continue
		}
		valOut.WriteByte(line[i])
		i++
	}

	return NewMapEntry(keyOut.String(), valOut.String()), nil
}
