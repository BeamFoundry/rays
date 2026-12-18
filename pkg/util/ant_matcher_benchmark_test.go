//go:build benchmark

package util_test

import (
	"time"

	. "github.com/BeamFoundry/rays/pkg/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gmeasure"
)

var antMatcherBenchSink bool

var _ = Describe("AntMatcher", Label("benchmark"), func() {
	It("measures fast-path matching against compiled regexp", func() {
		const opsPerSample = 10_000
		sampling := gmeasure.SamplingConfig{N: 15, Duration: 2 * time.Second}

		cases := []struct {
			name    string
			pattern string
			input   string
		}{
			{name: "MatchAll", pattern: "**", input: "/api/v1/products/42"},
			{name: "RootWildcard", pattern: "/**", input: "/api/v1/products/42"},
			{name: "ExactHit", pattern: "/login", input: "/login"},
			{name: "ExactMiss", pattern: "/login", input: "/api/v1/products/42"},
			{name: "PrefixHit", pattern: "/api/**", input: "/api/v1/products/42"},
			{name: "PrefixMiss", pattern: "/assets/**", input: "/api/v1/products/42"},
			{name: "SingleSegHit", pattern: "/api/products/*", input: "/api/products/42"},
			{name: "SingleSegMissSlash", pattern: "/api/products/*", input: "/api/products/42/reviews"},
			{name: "SuffixHit", pattern: "**/*.html", input: "/static/pages/index.html"},
			{name: "PrefixSuffixHit", pattern: "/**/*.html", input: "/static/pages/index.html"},
			{name: "SingleSegSuffixHit", pattern: "/api/*/users", input: "/api/42/users"},
			{name: "RegexpFallback", pattern: "/api/v?/products/*", input: "/api/v1/products/42"},
		}

		experiment := gmeasure.NewExperiment("AntMatcher fast paths vs regexp")
		defer func() {
			AddReportEntry(experiment.Name, experiment)
		}()

		for _, tc := range cases {
			m, err := AntMatcher{}.New(tc.pattern)
			Expect(err).NotTo(HaveOccurred())
			re, err := CompileAntRegexpForTest(tc.pattern)
			Expect(err).NotTo(HaveOccurred())
			inBytes := []byte(tc.input)

			experiment.SampleValue(
				tc.name+"/FastMatchString",
				func(_ int) float64 {
					start := time.Now()
					var res bool
					for range opsPerSample {
						res = m.MatchString(tc.input)
					}
					antMatcherBenchSink = res
					return float64(time.Since(start).Nanoseconds()) / float64(opsPerSample)
				},
				sampling,
				gmeasure.Units("ns/op"),
				gmeasure.Precision(2),
			)

			experiment.SampleValue(
				tc.name+"/FastMatchBytes",
				func(_ int) float64 {
					start := time.Now()
					var res bool
					for range opsPerSample {
						res = m.Match(inBytes)
					}
					antMatcherBenchSink = res
					return float64(time.Since(start).Nanoseconds()) / float64(opsPerSample)
				},
				sampling,
				gmeasure.Units("ns/op"),
				gmeasure.Precision(2),
			)

			experiment.SampleValue(
				tc.name+"/RegexpMatchString",
				func(_ int) float64 {
					start := time.Now()
					var res bool
					for range opsPerSample {
						res = re.MatchString(tc.input)
					}
					antMatcherBenchSink = res
					return float64(time.Since(start).Nanoseconds()) / float64(opsPerSample)
				},
				sampling,
				gmeasure.Units("ns/op"),
				gmeasure.Precision(2),
			)
		}
	})
})
