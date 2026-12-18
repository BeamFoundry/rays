package util

import (
	"bytes"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

type antMatchKind uint8

const (
	antRegexp antMatchKind = iota
	antMatchAll
	antExact
	antPrefix
	antSuffix
	antPrefixSuffix
	antSingleSegment
	antSingleSegmentSuffix
)

// AntMatcher is an implementation for Ant-style path patterns.
//
// Standard Ant path matching URLs rules apply :
//
//   - ? matches one character
//   - * matches zero or more characters
//   - ** matches zero or more directories in a path
//
// Examples
//
//   - "com/t?st.html" — matches "com/test.html" but also "com/tast.html" or "com/txst.html"
//   - "com/*.html" — matches all .html files in the com directory
//   - "com/**/test.html" — matches all test.html files underneath the com path
//   - "com/beamfoundry/**/*.html" — matches all .html files underneath the org/beamfoundry path
//   - "org/**/services/bla.html" — matches "org/beamfoundry/services/bla.html" but also "org/beamfoundry/testing/services/bla.html" and "org/services/bla.html"
type AntMatcher struct {
	pattern *regexp.Regexp
	prefix  string
	suffix  string
	orig    string
	kind    antMatchKind
}

// New() returns optionally an AntMatcher object pointer.
//
// Common Ant patterns are classified into zero-allocation fast paths; complex
// patterns fall back to a compiled [regexp.Regexp].
// In case the regexp compilation fails an [github.com/BeamFoundry/rays/pkg/lang.Error] will be returned.
func (this AntMatcher) New(pattern string) (*AntMatcher, Error) {
	m := AntMatcher{orig: pattern}
	if kind, prefix, suffix := classifyAntPattern(pattern); kind != antRegexp {
		m.kind = kind
		m.prefix = prefix
		m.suffix = suffix
		return &m, nil
	}

	p, err := compileAntRegexp(pattern)
	if err != nil {
		return nil, err
	}

	m.pattern = p
	return &m, nil
}

func classifyAntPattern(pattern string) (kind antMatchKind, prefix, suffix string) {
	firstStar := -1
	hasNonASCII := false
	//nolint:revive // not needed
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if c >= utf8.RuneSelf {
			hasNonASCII = true
			continue
		}
		switch c {
		case '\\', '?', '+', '(', ')', '|', '[', ']', '{', '}':
			return antRegexp, "", ""
		case '*':
			if firstStar == -1 {
				firstStar = i
			}
		}
	}
	if hasNonASCII && strings.ContainsRune(pattern, utf8.RuneError) {
		return antRegexp, "", ""
	}
	if firstStar == -1 {
		return antExact, "", ""
	}

	prefix = pattern[:firstStar]
	rest := pattern[firstStar+1:]

	// Double-star "**" (optionally consuming a single immediately following "/").
	if rest != "" && rest[0] == '*' {
		rest = rest[1:]
		if rest != "" && rest[0] == '/' {
			rest = rest[1:]
		}
		// Collapse an immediately following single "*" (e.g., "**/*.html", "/**/*"),
		// since in the regex translation ".*[^/]*?" is equivalent to ".*".
		if rest != "" && rest[0] == '*' {
			rest = rest[1:]
		}
		if strings.IndexByte(rest, '*') != -1 {
			return antRegexp, "", ""
		}
		suffix = rest
		switch {
		case prefix == "" && suffix == "":
			return antMatchAll, "", ""
		case suffix == "":
			return antPrefix, prefix, ""
		case prefix == "":
			return antSuffix, "", suffix
		default:
			return antPrefixSuffix, prefix, suffix
		}
	}

	// Single-star "*": fast-path when no additional "*" follows.
	if strings.IndexByte(rest, '*') != -1 {
		return antRegexp, "", ""
	}
	if rest == "" {
		return antSingleSegment, prefix, ""
	}
	return antSingleSegmentSuffix, prefix, rest
}

func compileAntRegexp(pattern string) (*regexp.Regexp, Error) {
	b := []byte(pattern)
	var buf bytes.Buffer
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		switch r {
		case '\\':
			buf.WriteRune(r)
			s, sz := utf8.DecodeRune(b[size:])
			buf.WriteRune(s)
			b = b[size+sz:]
			continue
		case '.':
			buf.WriteString("\\.")
		case '?':
			buf.WriteRune('.')
		case '*':
			if s, sz := utf8.DecodeRune(b[size:]); s == '*' {
				buf.WriteString(".*")
				b = b[size+sz:]
				if t, tz := utf8.DecodeRune(b); t == '/' {
					b = b[tz:]
				}
				continue
			}
			buf.WriteString("[^/]*?")
		case '^', '$':
			buf.WriteRune('\\')
			buf.WriteRune(r)
		default:
			buf.WriteRune(r)
		}
		b = b[size:]
	}
	body := buf.String()
	// Parse and normalize the ungrouped body with DotNL ((?s)) so "." ("?" and "**")
	// matches newlines consistently with "[^/]" ("*") and the fast paths, unbalanced
	// parentheses like "a)(b" are rejected, and open-ended "\Q" quotations cannot
	// swallow the enclosing "(?:...)" group.
	var p *regexp.Regexp
	re, err := syntax.Parse(body, syntax.Perl|syntax.DotNL)
	if err == nil {
		p, err = regexp.Compile("^(?:" + re.String() + ")$")
	}
	if err != nil {
		return nil, NewPatternSyntaxError(err.Error())
	}
	return p, nil
}

// Match() returns whether the n byte slice match the pattern.
//
// TODO: With 1.27 use generic method instead of two methods.
func (this *AntMatcher) Match(n []byte) bool {
	switch this.kind {
	case antMatchAll:
		return true
	case antExact:
		return string(n) == this.orig
	case antPrefix:
		return len(n) >= len(this.prefix) && string(n[:len(this.prefix)]) == this.prefix
	case antSuffix:
		return len(n) >= len(this.suffix) && string(n[len(n)-len(this.suffix):]) == this.suffix
	case antPrefixSuffix:
		return len(n) >= len(this.prefix)+len(this.suffix) &&
			string(n[:len(this.prefix)]) == this.prefix &&
			string(n[len(n)-len(this.suffix):]) == this.suffix
	case antSingleSegment:
		return len(n) >= len(this.prefix) &&
			string(n[:len(this.prefix)]) == this.prefix &&
			bytes.IndexByte(n[len(this.prefix):], '/') == -1
	case antSingleSegmentSuffix:
		return len(n) >= len(this.prefix)+len(this.suffix) &&
			string(n[:len(this.prefix)]) == this.prefix &&
			string(n[len(n)-len(this.suffix):]) == this.suffix &&
			bytes.IndexByte(n[len(this.prefix):len(n)-len(this.suffix)], '/') == -1
	default:
		return this.pattern.Match(n)
	}
}

// MatchString() returns whether the s string match the pattern
//
// TODO: With 1.27 use generic method instead of two methods.
func (this *AntMatcher) MatchString(s string) bool {
	switch this.kind {
	case antMatchAll:
		return true
	case antExact:
		return s == this.orig
	case antPrefix:
		return strings.HasPrefix(s, this.prefix)
	case antSuffix:
		return strings.HasSuffix(s, this.suffix)
	case antPrefixSuffix:
		return len(s) >= len(this.prefix)+len(this.suffix) &&
			strings.HasPrefix(s, this.prefix) &&
			strings.HasSuffix(s, this.suffix)
	case antSingleSegment:
		return strings.HasPrefix(s, this.prefix) &&
			strings.IndexByte(s[len(this.prefix):], '/') == -1
	case antSingleSegmentSuffix:
		return len(s) >= len(this.prefix)+len(this.suffix) &&
			strings.HasPrefix(s, this.prefix) &&
			strings.HasSuffix(s, this.suffix) &&
			strings.IndexByte(s[len(this.prefix):len(s)-len(this.suffix)], '/') == -1
	default:
		return this.pattern.MatchString(s)
	}
}

// String() returns the original string passed to the constructor
func (this *AntMatcher) String() string {
	return this.orig
}
