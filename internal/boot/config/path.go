package config

import (
	"strconv"
	"strings"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

// pathSegment represents a single decoded segment in a configuration path.
type pathSegment struct {
	value        string
	indexBracket bool
}

// sliceMatchRank records a single matched slice-index token along a traversed override prefix.
type sliceMatchRank struct {
	token     string
	canonical bool
}

// isWordByte reports whether b is an ASCII word character ([A-Za-z0-9_]).
func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// parseSliceIndexSegment parses a decoded non-negative integer slice index segment
// (e.g. "1", "+1", "01"), returning the parsed index, its match rank, and whether it is valid.
func parseSliceIndexSegment(seg string) (idx int, rank sliceMatchRank, ok bool) {
	parsed, err := strconv.Atoi(seg)
	if err != nil || parsed < 0 {
		return 0, sliceMatchRank{}, false
	}
	return parsed, sliceMatchRank{
		token:     seg,
		canonical: seg == strconv.Itoa(parsed),
	}, true
}

// parsePathSegments parses and validates a dot-separated configuration path into decoded segments.
// Unbracketed segments must consist of ASCII word characters ([A-Za-z0-9_]+); dot-separated
// bracketed segments ([...]) may contain any non-bracket characters and must be non-empty.
// Attached index brackets (e.g. books[0].title, matrix[0][1]) are parsed as explicit slice-index
// segments when their inner value is a valid non-negative integer.
func parsePathSegments(path string) ([]pathSegment, Error) {
	if path == "" {
		return nil, NewInvalidPathError(path)
	}

	var segments []pathSegment
	i := 0
	for i < len(path) {
		if path[i] == '[' {
			end := strings.IndexByte(path[i+1:], ']')
			if end <= 0 {
				return nil, NewInvalidPathError(path)
			}
			inner := path[i+1 : i+1+end]
			if strings.ContainsRune(inner, '[') {
				return nil, NewInvalidPathError(path)
			}
			segments = append(segments, pathSegment{value: inner})
			i += end + 2
		} else {
			start := i
			for i < len(path) && isWordByte(path[i]) {
				i++
			}
			if i == start {
				return nil, NewInvalidPathError(path)
			}
			segments = append(segments, pathSegment{value: path[start:i]})
		}

		for i < len(path) && path[i] == '[' {
			end := strings.IndexByte(path[i+1:], ']')
			if end <= 0 {
				return nil, NewInvalidPathError(path)
			}
			inner := path[i+1 : i+1+end]
			if strings.ContainsRune(inner, '[') {
				return nil, NewInvalidPathError(path)
			}
			if _, _, ok := parseSliceIndexSegment(inner); !ok {
				return nil, NewInvalidPathError(path)
			}
			segments = append(segments, pathSegment{value: inner, indexBracket: true})
			i += end + 2
		}

		if i < len(path) {
			if path[i] != '.' {
				return nil, NewInvalidPathError(path)
			}
			i++
			if i == len(path) {
				return nil, NewInvalidPathError(path)
			}
		}
	}

	return segments, nil
}

// parsePath parses and validates a configuration path into decoded literal segment strings.
func parsePath(path string) ([]string, Error) {
	parsed, err := parsePathSegments(path)
	if err != nil {
		return nil, err
	}
	segments := make([]string, len(parsed))
	for i, seg := range parsed {
		segments[i] = seg.value
	}
	return segments, nil
}

// lowerSegments returns a lowercased copy of segments.
func lowerSegments(segments []string) []string {
	lower := make([]string, len(segments))
	for i, seg := range segments {
		lower[i] = strings.ToLower(seg)
	}
	return lower
}

// encodeOverrideSegment encodes a single raw key or decoded path segment into a collision-free
// lowercase override map key using length-prefixed framing.
func encodeOverrideSegment(segment string) string {
	lower := strings.ToLower(segment)
	return strconv.Itoa(len(lower)) + ":" + lower
}

// encodeOverrideKey encodes lowercased or raw path segments into a collision-free override map key
// so a single literal map key can never collide with a multi-segment path.
func encodeOverrideKey(segments []string) string {
	parts := make([]string, len(segments))
	for i, seg := range segments {
		parts[i] = encodeOverrideSegment(seg)
	}
	return strings.Join(parts, ".")
}

// isActiveProfilesSegments reports whether segments match "rays.profiles.active" case-insensitively.
func isActiveProfilesSegments(segments []pathSegment) bool {
	return len(segments) == 3 &&
		!segments[1].indexBracket &&
		!segments[2].indexBracket &&
		strings.EqualFold(segments[0].value, activeProfilesRootKey) &&
		strings.EqualFold(segments[1].value, activeProfilesSectionKey) &&
		strings.EqualFold(segments[2].value, activeProfilesLeafKey)
}
