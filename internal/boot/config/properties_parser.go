package config

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/util"
)

const utf8BOM = "\xEF\xBB\xBF"

// parseProperties parses UTF-8 Java .properties content into ordered Entry[string, string] items.
// Supports # and ! comments, = / : / whitespace key-value separators, trailing backslash line
// continuations, standard Java escapes (\t, \n, \r, \f, \\, \=, \:, \ , \uXXXX), and canonicalizes
// escaped-dot (\.) key segments into bracketed Rays path syntax ([...]). Values are kept verbatim
// with no parse-time ${...} interpolation.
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
		if backslashIdx+6 > len(s) {
			return 0, 0, fmt.Errorf("incomplete unicode escape %q", s[backslashIdx:])
		}
		hexStr := s[backslashIdx+2 : backslashIdx+6]
		code, parseErr := strconv.ParseUint(hexStr, 16, 16)
		if parseErr != nil {
			return 0, 0, fmt.Errorf("invalid unicode escape \\u%s: %w", hexStr, parseErr)
		}
		return rune(code), backslashIdx + 6, nil
	default:
		decoded, size := utf8.DecodeRuneInString(s[backslashIdx+1:])
		return decoded, backslashIdx + 1 + size, nil
	}
}

func parsePropertyLine(line string) (KeyValueEntry[string, string], error) {
	var keyOut bytes.Buffer
	var curSeg bytes.Buffer
	curHasEscapedDot := false
	inBracket := false

	flushSeg := func() {
		if curHasEscapedDot {
			keyOut.WriteByte('[')
			keyOut.WriteString(curSeg.String())
			keyOut.WriteByte(']')
		} else {
			keyOut.WriteString(curSeg.String())
		}
		curSeg.Reset()
		curHasEscapedDot = false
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
			if decoded == '.' && !inBracket {
				curHasEscapedDot = true
			}
			curSeg.WriteRune(decoded)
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
			if curHasEscapedDot {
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
