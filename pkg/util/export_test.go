package util

import (
	"regexp"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

// AntMatchKindForTest exposes antMatchKind values for white-box tests in package util_test.
type AntMatchKindForTest = antMatchKind

const (
	AntMatchKindRegexp              = antRegexp
	AntMatchKindMatchAll            = antMatchAll
	AntMatchKindExact               = antExact
	AntMatchKindPrefix              = antPrefix
	AntMatchKindSuffix              = antSuffix
	AntMatchKindPrefixSuffix        = antPrefixSuffix
	AntMatchKindSingleSegment       = antSingleSegment
	AntMatchKindSingleSegmentSuffix = antSingleSegmentSuffix
)

// AntMatcherStateForTest holds internal fast-path state of an AntMatcher for white-box assertions.
type AntMatcherStateForTest struct {
	Prefix    string
	Suffix    string
	Kind      AntMatchKindForTest
	HasRegexp bool
}

// InspectAntMatcherForTest exposes internal fast-path state of an AntMatcher for white-box assertions.
func InspectAntMatcherForTest(m *AntMatcher) AntMatcherStateForTest {
	return AntMatcherStateForTest{
		Prefix:    m.prefix,
		Suffix:    m.suffix,
		Kind:      m.kind,
		HasRegexp: m.pattern != nil,
	}
}

// CompileAntRegexpForTest exposes compileAntRegexp for equivalence tests and benchmarks.
func CompileAntRegexpForTest(pattern string) (*regexp.Regexp, Error) {
	return compileAntRegexp(pattern)
}
