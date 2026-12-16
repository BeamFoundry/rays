package core_test

import (
	"reflect"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type sampleMode struct {
	Enum[sampleMode]
	FAST,
	SAFE Enum[sampleMode]
}

type sampleMultiAnnotation interface {
	_SampleMultiAnnotation()
	_Name_Alias() string
	_Enabled() bool
	_Retries() int
	_Ratio() float64
	_Timeout() time.Duration
	_Mode() sampleMode
	_ignoredWithArg(x string) string
	_ignoredMultiReturn() (string, error)
	ExportedIgnored() string
}

type sampleSingleAnnotation interface {
	_SampleSingleAnnotation()
	_Value_Val() string
}

type sampleNoPropsAnnotation interface {
	_SampleNoPropsAnnotation()
}

type sampleInvalidEmptySegment interface {
	_Trailing_() string
}

type sampleDuplicateAlias interface {
	_Name_Shared() string
	_Other_Shared() string
}

var _ = Describe("TypeCache", func() {
	Describe("Schema analysis", func() {
		It("builds and caches schemas following the annotation rules", func() {
			tc := NewTypeCache()

			schema, err := tc.Schema[ConditionalOnProfile]()
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Properties).To(HaveLen(1))
			Expect(schema.Properties).To(HaveKey("Name"))
			Expect(schema.Properties["Name"].Type).To(Equal(reflect.TypeFor[string]()))
			Expect(schema.Properties["Name"].Aliases).To(ConsistOf("Profile", "Profiles", "_"))
			Expect(schema.AliasIndex["Name"]).To(Equal("Name"))
			Expect(schema.AliasIndex["Profile"]).To(Equal("Name"))
			Expect(schema.AliasIndex["Profiles"]).To(Equal("Name"))
			Expect(schema.AliasIndex["_"]).To(Equal("Name"))

			// Cached instance returned on second lookup.
			schema2, err := tc.Schema[ConditionalOnProfile]()
			Expect(err).NotTo(HaveOccurred())
			Expect(schema2).To(BeIdenticalTo(schema))
		})

		It("does not add '_' alias when an annotation has multiple returning methods", func() {
			tc := NewTypeCache()

			schema, err := tc.Schema[ConditionalOnProperty]()
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Properties).To(HaveLen(3))
			Expect(schema.AliasIndex).NotTo(HaveKey("_"))
			Expect(schema.Properties["MatchIfMissing"].Type).To(Equal(reflect.TypeFor[bool]()))
		})

		It("ignores 0-return, parameterized, multi-return, and exported methods", func() {
			tc := NewTypeCache()

			schema, err := tc.Schema[sampleMultiAnnotation]()
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Properties).To(HaveLen(6))
			Expect(schema.Properties).To(HaveKey("Name"))
			Expect(schema.Properties).To(HaveKey("Enabled"))
			Expect(schema.Properties).To(HaveKey("Retries"))
			Expect(schema.Properties).To(HaveKey("Ratio"))
			Expect(schema.Properties).To(HaveKey("Timeout"))
			Expect(schema.Properties).To(HaveKey("Mode"))
			Expect(schema.AliasIndex).NotTo(HaveKey("_"))
		})

		It("produces an empty property map for marker-only annotations", func() {
			tc := NewTypeCache()

			for _, iface := range []reflect.Type{
				reflect.TypeFor[InitializingTask](),
				reflect.TypeFor[Prototype](),
				reflect.TypeFor[Singleton](),
				reflect.TypeFor[ConditionalOnMissingBeam](),
			} {
				schema, err := tc.SchemaFor(iface)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Properties).To(BeEmpty())
				Expect(schema.AliasIndex).To(BeEmpty())
			}
		})

		It("rejects invalid schemas and non-interface types", func() {
			tc := NewTypeCache()

			_, err := tc.SchemaFor(nil)
			Expect(err).To(HaveOccurred())

			_, err = tc.SchemaFor(reflect.TypeFor[int]())
			Expect(err).To(HaveOccurred())

			_, err = tc.Schema[sampleInvalidEmptySegment]()
			Expect(err).To(HaveOccurred())

			_, err = tc.Schema[sampleDuplicateAlias]()
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("Tag parsing", func() {
		It("parses canonical names, aliases, and single-property '_' shorthand into canonical keys only", func() {
			tc := NewTypeCache()

			type byCanonical struct {
				sampleSingleAnnotation `Value:"v1"`
			}
			type byAlias struct {
				sampleSingleAnnotation `Val:"v2"`
			}
			type byUnderscore struct {
				sampleSingleAnnotation `_:"v3"   `
			}

			for _, tcCase := range []struct {
				t        reflect.Type
				expected string
			}{
				{reflect.TypeFor[*byCanonical](), "v1"},
				{reflect.TypeFor[*byAlias](), "v2"},
				{reflect.TypeFor[*byUnderscore](), "v3"},
			} {
				vals, err := tc.Parse[sampleSingleAnnotation](tcCase.t)
				Expect(err).NotTo(HaveOccurred())
				Expect(vals).NotTo(BeNil())
				Expect(vals.Has("Value")).To(BeTrue())
				Expect(vals.Has("Val")).To(BeFalse())
				Expect(vals.Has("_")).To(BeFalse())
				Expect(vals.GetOrDefault[string]("Value", "")).To(Equal(tcCase.expected))
				Expect(vals.All()).To(Equal(map[string]any{"Value": tcCase.expected}))
				raw, ok := vals.Raw("Value")
				Expect(ok).To(BeTrue())
				Expect(raw).To(Equal(tcCase.expected))
			}
		})

		It("converts typed properties (string, bool, int, float64, time.Duration, Enum)", func() {
			tc := NewTypeCache()

			type annotated struct {
				sampleMultiAnnotation `Alias:"job" Enabled:"true" Retries:"3" Ratio:"1.5" Timeout:"250ms" Mode:"SAFE"`
			}

			vals, err := tc.Parse[sampleMultiAnnotation](reflect.TypeFor[*annotated]())
			Expect(err).NotTo(HaveOccurred())
			Expect(vals.Schema()).NotTo(BeNil())

			name, ok := vals.Get[string]("Name")
			Expect(ok).To(BeTrue())
			Expect(name).To(Equal("job"))

			Expect(vals.GetOrDefault[bool]("Enabled", false)).To(BeTrue())
			Expect(vals.GetOrDefault[int]("Retries", 0)).To(Equal(3))
			Expect(vals.GetOrDefault[float64]("Ratio", 0)).To(Equal(1.5))
			Expect(vals.GetOrDefault[time.Duration]("Timeout", 0)).To(Equal(250 * time.Millisecond))

			modeOpt := vals.GetOptional[sampleMode]("Mode")
			Expect(modeOpt.IsPresent()).To(BeTrue())
			modeVal, _ := modeOpt.Get()
			Expect(modeVal.Enum).To(Equal(sampleMode{}.New().SAFE))

			// Mismatched type request returns false / empty optional.
			_, wrongType := vals.Get[int]("Name")
			Expect(wrongType).To(BeFalse())
			Expect(vals.GetOptional[int]("Name").IsEmpty()).To(BeTrue())
		})

		It("returns Present() == false when annotation is absent and supports nil-safe AnnotationValues", func() {
			tc := NewTypeCache()

			type plain struct {
				Component
			}

			vals, err := tc.Parse[ConditionalOnProfile](reflect.TypeFor[*plain]())
			Expect(err).NotTo(HaveOccurred())
			Expect(vals.Present()).To(BeFalse())
			Expect(vals.Has("Name")).To(BeFalse())
			Expect(vals.GetOrDefault[string]("Name", "fallback")).To(Equal("fallback"))
			Expect(vals.GetOptional[string]("Name").IsEmpty()).To(BeTrue())
			Expect(vals.All()).To(BeEmpty())
			Expect(vals.Schema()).To(BeNil())
			_, rawOk := vals.Raw("Name")
			Expect(rawOk).To(BeFalse())

			var nilVals *AnnotationValues
			Expect(nilVals.Present()).To(BeFalse())
			Expect(nilVals.Schema()).To(BeNil())
			Expect(nilVals.Has("Name")).To(BeFalse())
			_, nilRawOk := nilVals.Raw("Name")
			Expect(nilRawOk).To(BeFalse())
			Expect(nilVals.GetOrDefault[string]("Name", "fallback")).To(Equal("fallback"))
			Expect(nilVals.All()).To(BeEmpty())

			fvals, ferr := tc.ParseField(nil)
			Expect(ferr).NotTo(HaveOccurred())
			Expect(fvals.Present()).To(BeFalse())

			_, invalidFieldErr := tc.ParseField(&reflect.StructField{
				Name: "Bad",
				Type: reflect.TypeFor[int](),
			})
			Expect(invalidFieldErr).To(HaveOccurred())
		})

		It("supports ParseForInterface", func() {
			tc := NewTypeCache()

			type customServer interface {
				Server
			}
			type host struct {
				customServer `_:"management"`
			}
			type plain struct {
				Component
			}

			vals, err := tc.ParseForInterface[Server](reflect.TypeFor[*host]())
			Expect(err).NotTo(HaveOccurred())
			Expect(vals.GetOrDefault[string]("Name", "")).To(Equal("management"))

			absent, err := tc.ParseForInterface[Server](reflect.TypeFor[*plain]())
			Expect(err).NotTo(HaveOccurred())
			Expect(absent.Present()).To(BeFalse())
		})

		It("returns an error on unknown tags, conflicting aliases, malformed syntax, and conversion failures", func() {
			tc := NewTypeCache()

			// Unknown tag on multi-property annotation
			type unknownTag struct {
				ConditionalOnProperty `Name:"a" Unknown:"b"`
			}
			_, err := tc.Parse[ConditionalOnProperty](reflect.TypeFor[*unknownTag]())
			Expect(err).To(HaveOccurred())

			// '_' tag on multi-property annotation
			type invalidUnderscore struct {
				ConditionalOnProperty `_:"a"`
			}
			_, err = tc.Parse[ConditionalOnProperty](reflect.TypeFor[*invalidUnderscore]())
			Expect(err).To(HaveOccurred())

			// Any tag (including whitespace-only) on 0-property annotation
			type tagOnMarker struct {
				sampleNoPropsAnnotation `Name:"nope"`
			}
			_, err = tc.Parse[sampleNoPropsAnnotation](reflect.TypeFor[*tagOnMarker]())
			Expect(err).To(HaveOccurred())

			type whitespaceTagOnMarker struct {
				sampleNoPropsAnnotation `   `
			}
			_, err = tc.Parse[sampleNoPropsAnnotation](reflect.TypeFor[*whitespaceTagOnMarker]())
			Expect(err).To(HaveOccurred())

			// Conflicting aliases for the same canonical property
			type duplicateAlias struct {
				ConditionalOnProfile `Name:"dev" Profile:"prod"`
			}
			_, err = tc.Parse[ConditionalOnProfile](reflect.TypeFor[*duplicateAlias]())
			Expect(err).To(HaveOccurred())

			type duplicateUnderscore struct {
				ConditionalOnProfile `Name:"dev" _:"prod"`
			}
			_, err = tc.Parse[ConditionalOnProfile](reflect.TypeFor[*duplicateUnderscore]())
			Expect(err).To(HaveOccurred())

			// Type conversion failure
			type badBool struct {
				ConditionalOnProperty `Name:"a" MatchIfMissing:"not-a-bool"`
			}
			_, err = tc.Parse[ConditionalOnProperty](reflect.TypeFor[*badBool]())
			Expect(err).To(HaveOccurred())

			// Malformed struct tags
			for _, badTag := range []reflect.StructTag{
				`Name`,
				`Name:"unclosed`,
				`Name:"a"HavingValue:"b"`,
				`:"missing-key"`,
				`Name:"\x"`,
			} {
				field := reflect.StructField{
					Name:      "ConditionalOnProperty",
					Type:      reflect.TypeFor[ConditionalOnProperty](),
					Tag:       badTag,
					Anonymous: true,
				}
				_, err = tc.ParseField(&field)
				Expect(err).To(HaveOccurred(), "expected syntax error for tag: %q", string(badTag))
			}
		})

		It("invokes TagValueResolver before type conversion and propagates resolver errors", func() {
			props := map[string]string{
				"${app.enabled}": "true",
				"${app.timeout}": "2s",
				"${app.name}":    "resolved-job",
			}
			tc := NewTypeCache(WithTagValueResolver(func(raw string) (string, Error) {
				if strings.HasPrefix(raw, "${") && strings.HasSuffix(raw, "}") {
					if v, ok := props[raw]; ok {
						return v, nil
					}
					return "", NewError("UnresolvedPlaceholder", "unknown placeholder", "raw", raw)
				}
				return raw, nil
			}))

			type templated struct {
				sampleMultiAnnotation `Name:"${app.name}" Enabled:"${app.enabled}" Timeout:"${app.timeout}"`
			}
			vals, err := tc.Parse[sampleMultiAnnotation](reflect.TypeFor[*templated]())
			Expect(err).NotTo(HaveOccurred())
			Expect(vals.GetOrDefault[string]("Name", "")).To(Equal("resolved-job"))
			Expect(vals.GetOrDefault[bool]("Enabled", false)).To(BeTrue())
			Expect(vals.GetOrDefault[time.Duration]("Timeout", 0)).To(Equal(2 * time.Second))

			type missingPlaceholder struct {
				sampleMultiAnnotation `Name:"${missing.key}"`
			}
			_, err = tc.Parse[sampleMultiAnnotation](reflect.TypeFor[*missingPlaceholder]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("UnresolvedPlaceholder"))

			derived := NewTypeCache().WithResolver(func(raw string) (string, Error) {
				return "derived:" + raw, nil
			})
			type simple struct {
				sampleSingleAnnotation `_:"val"`
			}
			dvals, derr := derived.Parse[sampleSingleAnnotation](reflect.TypeFor[*simple]())
			Expect(derr).NotTo(HaveOccurred())
			Expect(dvals.GetOrDefault[string]("Value", "")).To(Equal("derived:val"))
		})
	})

	Describe("Discovery helpers", func() {
		It("safely handles nil and non-struct reflect.Type without panicking", func() {
			tc := NewTypeCache()

			Expect(tc.FindFieldWithAnnotation[Service](nil)).To(BeNil())
			Expect(tc.FindFieldWithAnnotation[Service](reflect.TypeFor[int]())).To(BeNil())
			Expect(tc.FindFieldWithAnnotation[Service](reflect.TypeFor[Stereotype]())).To(BeNil())
			Expect(tc.HasAnnotation[Service](reflect.TypeFor[Stereotype]())).To(BeFalse())
			Expect(tc.FindFieldForInterface[Stereotype](nil)).To(BeNil())
			Expect(tc.FindFieldsForInterface[BeamAttribute](reflect.TypeFor[Stereotype]())).To(BeEmpty())
			Expect(GetFieldFirstTag(nil, []string{"Name"})).To(BeEmpty())
		})

		It("finds implementing types via generic FindTypesImplementing", func() {
			tc := NewTypeCache()

			types := tc.FindTypesImplementing[Stereotype]()
			Expect(len(types)).To(BeNumerically(">", 1))

			configProviders := tc.FindTypesImplementing[Configuration](reflect.TypeFor[BeamProvider]())
			Expect(configProviders).To(HaveLen(1))

			_, ok := tc.InstantiateUniqueImplementer[Stereotype]()
			Expect(ok).To(BeFalse())
		})
	})
})
