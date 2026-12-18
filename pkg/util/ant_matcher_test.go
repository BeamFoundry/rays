package util_test

import (
	"fmt"
	"testing"
	"time"

	. "github.com/BeamFoundry/rays/pkg/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gmeasure"
)

var antMatcherBenchSink bool

var _ = Describe("AntMatcher", func() {
	It("can match a ? as any character", func() {
		p, err := AntMatcher{}.New("pkg/t?st.go")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.Match([]byte("pkg/test.go"))).To(BeTrue())
		Expect(p.MatchString("pkg/test.go")).To(BeTrue())
		Expect(p.MatchString("pkg/st.go")).To(BeFalse())
		Expect(p.MatchString("pkg/testago")).To(BeFalse())
	})

	It("can match a * as any character except /", func() {
		p, err := AntMatcher{}.New("pkg/*.go")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.String()).To(Equal("pkg/*.go"))
		Expect(p.MatchString("pkg/test.go")).To(BeTrue())
		Expect(p.MatchString("pkg/test/test.go")).To(BeFalse())
	})

	It("can match a ** as any character", func() {
		p, err := AntMatcher{}.New("pkg/**.go")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.MatchString("pkg/test.go")).To(BeTrue())
		Expect(p.MatchString("pkg/test/test.go")).To(BeTrue())
	})

	It("can match a ** as zero or more directories", func() {
		p, err := AntMatcher{}.New("pkg/**/test.go")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.MatchString("pkg/test.go")).To(BeTrue())
		Expect(p.MatchString("pkg/pkg/test.go")).To(BeTrue())
	})

	It("can match special characters", func() {
		p, err := AntMatcher{}.New("pkg/^*$.go")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.MatchString("pkg/^test$.go")).To(BeTrue())
	})

	It("will return an error on pattern matching error", func() {
		for _, invalid := range []string{"pkg/\\?[a", "/api/[unclosed", "/api/(unclosed"} {
			_, err := AntMatcher{}.New(invalid)
			Expect(err).To(HaveOccurred(), "pattern %q should fail compilation", invalid)
		}
	})

	It("classifies common patterns into fast paths and complex patterns into regexp fallback", func() {
		tests := []struct {
			pattern    string
			wantKind   AntMatchKindForTest
			wantPrefix string
			wantSuffix string
			wantRegexp bool
		}{
			// Match-all
			{pattern: "**", wantKind: AntMatchKindMatchAll},
			{pattern: "**/", wantKind: AntMatchKindMatchAll},
			{pattern: "**/*", wantKind: AntMatchKindMatchAll},
			{pattern: "***", wantKind: AntMatchKindMatchAll},

			// Exact literal
			{pattern: "", wantKind: AntMatchKindExact},
			{pattern: "/", wantKind: AntMatchKindExact},
			{pattern: "/login", wantKind: AntMatchKindExact},
			{pattern: "/health", wantKind: AntMatchKindExact},
			{pattern: "/admin", wantKind: AntMatchKindExact},
			{pattern: "/v1.0/status", wantKind: AntMatchKindExact},
			{pattern: "/a^b$c", wantKind: AntMatchKindExact},
			{pattern: "/café/info", wantKind: AntMatchKindExact},

			// Prefix wildcard
			{pattern: "/**", wantKind: AntMatchKindPrefix, wantPrefix: "/"},
			{pattern: "/**/", wantKind: AntMatchKindPrefix, wantPrefix: "/"},
			{pattern: "/**/*", wantKind: AntMatchKindPrefix, wantPrefix: "/"},
			{pattern: "/api/**", wantKind: AntMatchKindPrefix, wantPrefix: "/api/"},
			{pattern: "/api/**/", wantKind: AntMatchKindPrefix, wantPrefix: "/api/"},
			{pattern: "/api/**/*", wantKind: AntMatchKindPrefix, wantPrefix: "/api/"},
			{pattern: "/assets/**", wantKind: AntMatchKindPrefix, wantPrefix: "/assets/"},
			{pattern: "/api**", wantKind: AntMatchKindPrefix, wantPrefix: "/api"},
			{pattern: "/café/**", wantKind: AntMatchKindPrefix, wantPrefix: "/café/"},

			// Suffix wildcard
			{pattern: "**/*.html", wantKind: AntMatchKindSuffix, wantSuffix: ".html"},
			{pattern: "**.go", wantKind: AntMatchKindSuffix, wantSuffix: ".go"},
			{pattern: "**/test.go", wantKind: AntMatchKindSuffix, wantSuffix: "test.go"},
			{pattern: "***/", wantKind: AntMatchKindSuffix, wantSuffix: "/"},

			// Prefix + suffix wildcard
			{pattern: "/**/*.html", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "/", wantSuffix: ".html"},
			{pattern: "/static/**/*.css", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "/static/", wantSuffix: ".css"},
			{pattern: "pkg/**.go", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "pkg/", wantSuffix: ".go"},
			{pattern: "pkg/**/test.go", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "pkg/", wantSuffix: "test.go"},
			{pattern: "pkg/**//test.go", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "pkg/", wantSuffix: "/test.go"},
			{pattern: "org/**/services/bla.html", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "org/", wantSuffix: "services/bla.html"},
			{pattern: "/a/**a", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "/a/", wantSuffix: "a"},
			{pattern: "/**/*/", wantKind: AntMatchKindPrefixSuffix, wantPrefix: "/", wantSuffix: "/"},

			// Single-segment wildcard
			{pattern: "/api/products/*", wantKind: AntMatchKindSingleSegment, wantPrefix: "/api/products/"},
			{pattern: "/*", wantKind: AntMatchKindSingleSegment, wantPrefix: "/"},
			{pattern: "*", wantKind: AntMatchKindSingleSegment, wantPrefix: ""},

			// Single-segment wildcard with suffix
			{pattern: "pkg/*.go", wantKind: AntMatchKindSingleSegmentSuffix, wantPrefix: "pkg/", wantSuffix: ".go"},
			{pattern: "/api/*/users", wantKind: AntMatchKindSingleSegmentSuffix, wantPrefix: "/api/", wantSuffix: "/users"},
			{pattern: "*.html", wantKind: AntMatchKindSingleSegmentSuffix, wantPrefix: "", wantSuffix: ".html"},
			{pattern: "pkg/^*$.go", wantKind: AntMatchKindSingleSegmentSuffix, wantPrefix: "pkg/^", wantSuffix: "$.go"},
			{pattern: "/*/", wantKind: AntMatchKindSingleSegmentSuffix, wantPrefix: "/", wantSuffix: "/"},
			{pattern: "a*a", wantKind: AntMatchKindSingleSegmentSuffix, wantPrefix: "a", wantSuffix: "a"},

			// Regexp fallbacks: ?, \, regex metacharacters, complex wildcards, invalid UTF-8
			{pattern: "pkg/t?st.go", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/\\*", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/v+", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/(v1|v2)", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/[0-9]", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/a{2}", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/a|b", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/*/items/*", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/**/users/**", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/**/foo/*.go", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "**/*/*.html", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "**//*.html", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/**/**", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/****", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "*/**", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "*foo*", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "\xff/**", wantKind: AntMatchKindRegexp, wantRegexp: true},
			{pattern: "/api/\xff", wantKind: AntMatchKindRegexp, wantRegexp: true},
		}

		for _, tc := range tests {
			m, err := AntMatcher{}.New(tc.pattern)
			Expect(err).NotTo(HaveOccurred(), "pattern %q", tc.pattern)
			Expect(m.String()).To(Equal(tc.pattern))

			kind, prefix, suffix, hasRegexp := InspectAntMatcherForTest(m)
			Expect(kind).To(Equal(tc.wantKind), "pattern %q kind", tc.pattern)
			Expect(prefix).To(Equal(tc.wantPrefix), "pattern %q prefix", tc.pattern)
			Expect(suffix).To(Equal(tc.wantSuffix), "pattern %q suffix", tc.pattern)
			Expect(hasRegexp).To(Equal(tc.wantRegexp), "pattern %q hasRegexp", tc.pattern)
		}
	})

	It("matches identically to compiled regex across all fast-path and fallback patterns", func() {
		patterns := []string{
			"**", "**/", "**/*", "***",
			"", "/", "/login", "/health", "/v1.0/status", "/a^b$c", "/café/info",
			"/**", "/**/", "/**/*", "/api/**", "/api/**/", "/api/**/*", "/assets/**", "/api**", "/café/**",
			"**/*.html", "**.go", "**/test.go", "***/",
			"/**/*.html", "/static/**/*.css", "pkg/**.go", "pkg/**/test.go", "pkg/**//test.go",
			"org/**/services/bla.html", "/a/**a", "/**/*/", "/a/***/a", "/a/**/*/a",
			"/api/products/*", "/*", "*",
			"pkg/*.go", "/api/*/users", "*.html", "pkg/^*$.go", "/*/", "a*a",
			"pkg/t?st.go", "/api/v+", "/api/(v1|v2)", "/api/[0-9]+",
			"/api/*/items/*", "/api/**/users/**", "/api/**/foo/*.go",
			"**/*/*.html", "**//*.html", "/**/**", "*/**", "*foo*", "\xff/**",
		}

		inputs := []string{
			"", "/", "//",
			"/login", "/login/", "/login/extra", "/health", "/v1.0/status", "/v1X0/status", "/a^b$c",
			"/café/info", "/café/a/b",
			"/api", "/api/", "/api/v1", "/api/v2", "/api/v", "/api/vvv", "/api/123",
			"/api/products", "/api/products/", "/api/products/123", "/api/products/123/", "/api/products/123/details",
			"/api/123/users", "/api//users", "/api/users", "/api/123/456/users", "/api/123/users/extra",
			"/api/1/items/2", "/api/1/items/2/3", "/api/a/users/b/c", "/api/a/foo/bar.go", "/api/a/foo/x/bar.go",
			"/assets/js/app.js", "/apiv2",
			"index.html", ".html", "/.html", "/index.html", "/a/b/c.html", "/a/b/c.htm",
			"/static/app.css", "/static/css/theme/app.css",
			"pkg/test.go", "pkg/.go", "pkg/a/test.go", "pkg/a/b/test.go", "pkg//test.go", "pkg/a/b//test.go",
			"pkg/mytest.go", "pkg/test.go.bak", "pkg/^test$.go", "pkg/^a/b$.go", "pkg/tast.go", "pkg/tst.go",
			"org/services/bla.html", "org/beamfoundry/services/bla.html", "org/beamfoundry/testing/services/bla.html",
			"/a/", "/a/a", "/a//a", "/a/x/a", "/a/x/y/a",
			"a", "aa", "aba", "a/a", "foo", "xfooy",
			"\xff/test", "\ufffd/test",
			"\n", "\n/", "/api/a\nb", "/a/b\nc.html", "/a\nb/c.html", "pkg/t\nst.go",
		}

		for _, pat := range patterns {
			m, err := AntMatcher{}.New(pat)
			Expect(err).NotTo(HaveOccurred(), "New(%q)", pat)
			re, err := CompileAntRegexpForTest(pat)
			Expect(err).NotTo(HaveOccurred(), "CompileAntRegexpForTest(%q)", pat)

			for _, in := range inputs {
				want := re.MatchString(in)
				Expect(m.MatchString(in)).To(Equal(want), "MatchString pattern=%q input=%q", pat, in)
				Expect(m.Match([]byte(in))).To(Equal(want), "Match pattern=%q input=%q", pat, in)
			}
		}
	})

	It("does not leak fields when New is called on an existing AntMatcher value", func() {
		m1, err := AntMatcher{}.New("/api/**/*.html")
		Expect(err).NotTo(HaveOccurred())

		m2, err := (*m1).New("/login")
		Expect(err).NotTo(HaveOccurred())
		kind, prefix, suffix, hasRegexp := InspectAntMatcherForTest(m2)
		Expect(kind).To(Equal(AntMatchKindExact))
		Expect(prefix).To(BeEmpty())
		Expect(suffix).To(BeEmpty())
		Expect(hasRegexp).To(BeFalse())
		Expect(m2.MatchString("/login")).To(BeTrue())
		Expect(m2.MatchString("/api/a.html")).To(BeFalse())

		m3, err := (*m1).New("pkg/t?st.go")
		Expect(err).NotTo(HaveOccurred())
		kind, prefix, suffix, hasRegexp = InspectAntMatcherForTest(m3)
		Expect(kind).To(Equal(AntMatchKindRegexp))
		Expect(prefix).To(BeEmpty())
		Expect(suffix).To(BeEmpty())
		Expect(hasRegexp).To(BeTrue())
		Expect(m3.MatchString("pkg/test.go")).To(BeTrue())
		Expect(m3.MatchString("/api/a.html")).To(BeFalse())
	})

	It("performs zero allocations on all fast paths for MatchString and Match", func() {
		cases := []struct {
			pattern string
			input   string
		}{
			{pattern: "**", input: "/api/v1/products/42"},
			{pattern: "/**", input: "/api/v1/products/42"},
			{pattern: "/login", input: "/login"},
			{pattern: "/api/**", input: "/api/v1/products/42"},
			{pattern: "/api/products/*", input: "/api/products/42"},
			{pattern: "**/*.html", input: "/static/pages/index.html"},
			{pattern: "/**/*.html", input: "/static/pages/index.html"},
			{pattern: "/api/*/users", input: "/api/42/users"},
		}

		for _, tc := range cases {
			m, err := AntMatcher{}.New(tc.pattern)
			Expect(err).NotTo(HaveOccurred())
			inBytes := []byte(tc.input)

			Expect(testing.AllocsPerRun(100, func() {
				antMatcherBenchSink = m.MatchString(tc.input)
			})).To(BeZero(), "MatchString(%q, %q)", tc.pattern, tc.input)

			Expect(testing.AllocsPerRun(100, func() {
				antMatcherBenchSink = m.Match(inBytes)
			})).To(BeZero(), "Match(%q, %q)", tc.pattern, tc.input)
		}
	})

	Context("benchmarks", Label("benchmark"), func() {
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
					fmt.Sprintf("%s/FastMatchString", tc.name),
					func(idx int) float64 {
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
					fmt.Sprintf("%s/FastMatchBytes", tc.name),
					func(idx int) float64 {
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
					fmt.Sprintf("%s/RegexpMatchString", tc.name),
					func(idx int) float64 {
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
})
