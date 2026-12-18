package util

import (
	"regexp"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

// AntMatchKindForTest exposes antMatchKind values for white-box tests in package util_test.
type AntMatchKindForTest = antMatchKind

const (
	AntMatchKindRegexp               = antRegexp
	AntMatchKindMatchAll             = antMatchAll
	AntMatchKindExact                = antExact
	AntMatchKindPrefix               = antPrefix
	AntMatchKindSuffix               = antSuffix
	AntMatchKindPrefixSuffix         = antPrefixSuffix
	AntMatchKindSingleSegment        = antSingleSegment
	AntMatchKindSingleSegmentSuffix  = antSingleSegmentSuffix
)

// InspectAntMatcherForTest exposes internal fast-path state of an AntMatcher for white-box assertions.
func InspectAntMatcherForTest(m *AntMatcher) (kind AntMatchKindForTest, prefix, suffix string, hasRegexp bool) {
	return m.kind, m.prefix, m.suffix, m.pattern != nil
}

// CompileAntRegexpForTest exposes compileAntRegexp for equivalence tests and benchmarks.
func CompileAntRegexpForTest(pattern string) (*regexp.Regexp, Error) {
	return compileAntRegexp(pattern)
}
