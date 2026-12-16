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

type mutualGroupA struct {
	_ ConditionalOnAny[mutualGroupB]
}

type mutualGroupB struct {
	_ ConditionalOnAll[mutualGroupA]
}

type ExportedGenericCond[T any] interface {
	BeamConditional
	_ExportedGenericCond(T)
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
				Expect(vals.GetOrDefault("Value", "")).To(Equal(tcCase.expected))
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

			Expect(vals.GetOrDefault("Enabled", false)).To(BeTrue())
			Expect(vals.GetOrDefault("Retries", 0)).To(Equal(3))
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
			Expect(vals.GetOrDefault("Name", "fallback")).To(Equal("fallback"))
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
			Expect(nilVals.GetOrDefault("Name", "fallback")).To(Equal("fallback"))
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
			Expect(vals.GetOrDefault("Name", "")).To(Equal("management"))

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
			Expect(vals.GetOrDefault("Name", "")).To(Equal("resolved-job"))
			Expect(vals.GetOrDefault("Enabled", false)).To(BeTrue())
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
			Expect(dvals.GetOrDefault("Value", "")).To(Equal("derived:val"))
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

			provider, ok := tc.InstantiateUniqueImplementer[BeamProvider](reflect.TypeFor[Configuration]())
			Expect(ok).To(BeTrue())
			Expect(provider).NotTo(BeNil())

			_, ok = tc.InstantiateUniqueImplementer[Stereotype]()
			Expect(ok).To(BeFalse())
		})
	})

	Describe("Annotation groups", func() {
		It("discovers ConditionalOnAll and ConditionalOnAny groups with repeated, blank, and nested members", func() {
			tc := NewTypeCache()

			type grouped struct {
				Component
				ConditionalOnAll[struct {
					ConditionalOnProfile  `Name:"dev"`
					ConditionalOnProperty `Name:"app.enabled"`
				}]
				ConditionalOnAny[struct {
					_ ConditionalOnProperty `Name:"app.a"`
					_ ConditionalOnProperty `Name:"app.b"`
					_ ConditionalOnAll[struct {
						ConditionalOnProfile  `Name:"staging"`
						ConditionalOnProperty `Name:"app.c"`
					}]
				}]
				_ ConditionalOnAny[struct {
					ConditionalOnCGO
					ConditionalOnNoCGO
				}]
			}

			groups, err := tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*grouped]())
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(HaveLen(3))

			modes := AnnotationGroupMode{}.New()
			Expect(groups[0].Mode).To(Equal(modes.ALL))
			Expect(groups[0].Fields).To(HaveLen(2))
			Expect(groups[0].Fields[0].Type).To(Equal(reflect.TypeFor[ConditionalOnProfile]()))
			Expect(groups[0].Fields[1].Type).To(Equal(reflect.TypeFor[ConditionalOnProperty]()))
			Expect(groups[0].Groups).To(BeEmpty())

			Expect(groups[1].Mode).To(Equal(modes.ANY))
			Expect(groups[1].Fields).To(HaveLen(2))
			Expect(groups[1].Fields[0].Tag).To(Equal(reflect.StructTag(`Name:"app.a"`)))
			Expect(groups[1].Fields[1].Tag).To(Equal(reflect.StructTag(`Name:"app.b"`)))
			Expect(groups[1].Groups).To(HaveLen(1))
			Expect(groups[1].Groups[0].Mode).To(Equal(modes.ALL))
			Expect(groups[1].Groups[0].Fields).To(HaveLen(2))

			Expect(groups[2].Mode).To(Equal(modes.ANY))
			Expect(groups[2].Fields).To(HaveLen(2))
		})

		It("ignores empty groups and groups containing only empty nested groups", func() {
			tc := NewTypeCache()

			type onlyEmpty struct {
				Component
				ConditionalOnAll[struct{}]
				ConditionalOnAny[struct{}]
				_ ConditionalOnAll[struct {
					ConditionalOnAny[struct{}]
				}]
			}

			groups, err := tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*onlyEmpty]())
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(BeEmpty())

			type mixedEmptyAndReal struct {
				Component
				ConditionalOnAny[struct {
					ConditionalOnAll[struct{}]
					ConditionalOnProfile `Name:"dev"`
				}]
			}

			groups, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*mixedEmptyAndReal]())
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(HaveLen(1))
			Expect(groups[0].Fields).To(HaveLen(1))
			Expect(groups[0].Groups).To(BeEmpty())
		})

		It("enforces type-parameter isolation and does not treat group marker methods as tag properties", func() {
			tc := NewTypeCache()

			type otherAll[T any] interface {
				All[BeamAttribute]
				_Group(T)
			}
			type host struct {
				otherAll[struct {
					Primary
				}]
			}

			condGroups, err := tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*host]())
			Expect(err).NotTo(HaveOccurred())
			Expect(condGroups).To(BeEmpty())

			attrGroups, err := tc.FindAnnotationGroups[BeamAttribute](reflect.TypeFor[*host]())
			Expect(err).NotTo(HaveOccurred())
			Expect(attrGroups).To(HaveLen(1))
			Expect(attrGroups[0].Fields).To(HaveLen(1))

			schema, err := tc.Schema[ConditionalOnAll[struct {
				ConditionalOnProfile
			}]]()
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Properties).To(BeEmpty())
		})

		It("safely handles nil/non-struct inputs and rejects invalid group definitions", func() {
			tc := NewTypeCache()

			groups, err := tc.FindAnnotationGroups[BeamConditional](nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(BeEmpty())

			groups, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[int]())
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(BeEmpty())

			// Group field with struct tag
			type taggedGroup struct { //nolint:tagliatelle // intentional invalid tag on generic group field
				ConditionalOnAny[struct {
					ConditionalOnProfile `Name:"dev"`
				}] `Name:"invalid"`
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*taggedGroup]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			// Non-struct type argument
			type nonStructGroup struct {
				ConditionalOnAll[int]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*nonStructGroup]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Unsupported field inside group struct
			type badMember struct {
				ConditionalOnAny[struct {
					Name string
				}]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*badMember]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Group implementing both All and Any
			type bothAllAndAny[T any] interface {
				All[BeamConditional]
				Any[BeamConditional]
				_Group(T)
			}
			type invalidModeHost struct {
				bothAllAndAny[struct {
					ConditionalOnProfile
				}]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*invalidModeHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Group missing _Group(T)
			type missingGroupMethod interface {
				All[BeamConditional]
			}
			type missingMethodHost struct {
				missingGroupMethod
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*missingMethodHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Error inside nested group propagates
			type badNestedGroup struct {
				ConditionalOnAll[struct {
					ConditionalOnAny[int]
				}]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*badNestedGroup]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Direct self-cycle inside group members
			type cyclicMembers struct {
				_ ConditionalOnAll[cyclicMembers]
			}
			type cyclicHost struct {
				ConditionalOnAll[cyclicMembers]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*cyclicHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Self-referential host
			type selfCyclicHost struct {
				ConditionalOnAll[selfCyclicHost]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*selfCyclicHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Mutual recursion across two group types
			type mutualHost struct {
				ConditionalOnAll[mutualGroupA]
			}
			_, err = tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*mutualHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Reusing the same named group struct in separate sibling branches remains valid
			// and preserves each occurrence's Mode while memoizing empty and non-empty bodies.
			type sharedBranch struct {
				ConditionalOnProfile `Name:"dev"`
			}
			type emptyShared struct{}
			type siblingReuseHost struct {
				ConditionalOnAll[struct {
					_ ConditionalOnAll[sharedBranch]
					_ ConditionalOnAny[sharedBranch]
					_ ConditionalOnAll[emptyShared]
					_ ConditionalOnAny[emptyShared]
				}]
			}
			modes := AnnotationGroupMode{}.New()
			reused, err := tc.FindAnnotationGroups[BeamConditional](reflect.TypeFor[*siblingReuseHost]())
			Expect(err).NotTo(HaveOccurred())
			Expect(reused).To(HaveLen(1))
			Expect(reused[0].Groups).To(HaveLen(2))
			Expect(reused[0].Groups[0].Mode).To(Equal(modes.ALL))
			Expect(reused[0].Groups[1].Mode).To(Equal(modes.ANY))
			Expect(reused[0].Groups[0].Fields).To(HaveLen(1))
			Expect(reused[0].Groups[1].Fields).To(HaveLen(1))

			// Non-interface type parameter I returns AnnotationSchemaError instead of panicking.
			_, err = tc.FindAnnotationGroups[int](reflect.TypeFor[*siblingReuseHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))
		})

		It("builds and caches ScopedAnnotationType and resolves lookups against it", func() {
			tc := NewTypeCache()

			Expect(tc.ScopedAnnotationType(nil)).To(BeNil())
			Expect(tc.ScopedAnnotationType(&reflect.StructField{})).To(BeNil())

			field := &reflect.StructField{
				Name: "_",
				Type: reflect.TypeFor[ConditionalOnProfile](),
				Tag:  `Name:"dev"`,
			}
			scoped := tc.ScopedAnnotationType(field)
			Expect(scoped).NotTo(BeNil())
			// Second call hits cache and returns identical type.
			Expect(tc.ScopedAnnotationType(field)).To(Equal(scoped))
			// Preserves exported condition type name for raw FieldByName lookup.
			rawByName, hasByName := scoped.Elem().FieldByName("ConditionalOnProfile")
			Expect(hasByName).To(BeTrue())
			Expect(rawByName.Tag).To(Equal(reflect.StructTag(`Name:"dev"`)))

			// Unexported interface type falls back to "Annotation" without panicking.
			type unexportedCond interface {
				BeamConditional
				_unexportedCond()
			}
			unexportedScoped := tc.ScopedAnnotationType(&reflect.StructField{
				Name: "_",
				Type: reflect.TypeFor[unexportedCond](),
			})
			Expect(unexportedScoped).NotTo(BeNil())
			_, hasFallbackName := unexportedScoped.Elem().FieldByName("Annotation")
			Expect(hasFallbackName).To(BeTrue())
			Expect(tc.FindFieldWithAnnotation[unexportedCond](unexportedScoped)).NotTo(BeNil())

			// Exported instantiated generic interface (name contains "[" and "]") falls back
			// to "Annotation" instead of panicking in reflect.StructOf.
			genericScoped := tc.ScopedAnnotationType(&reflect.StructField{
				Name: "_",
				Type: reflect.TypeFor[ExportedGenericCond[string]](),
			})
			Expect(genericScoped).NotTo(BeNil())
			_, hasGenericFallback := genericScoped.Elem().FieldByName("Annotation")
			Expect(hasGenericFallback).To(BeTrue())
			Expect(tc.FindFieldWithAnnotation[ExportedGenericCond[string]](genericScoped)).NotTo(BeNil())

			// Unnamed interface type (empty Name) falls back to "Annotation" without panicking.
			anonScoped := tc.ScopedAnnotationType(&reflect.StructField{
				Name: "_",
				Type: reflect.TypeFor[interface{ BeamConditional }](),
			})
			Expect(anonScoped).NotTo(BeNil())
			_, hasAnonFallback := anonScoped.Elem().FieldByName("Annotation")
			Expect(hasAnonFallback).To(BeTrue())

			// Matching lookups
			found := tc.FindFieldWithAnnotation[ConditionalOnProfile](scoped)
			Expect(found).NotTo(BeNil())
			Expect(found.Anonymous).To(BeTrue())
			Expect(found.Tag).To(Equal(reflect.StructTag(`Name:"dev"`)))

			vals, err := tc.Parse[ConditionalOnProfile](scoped)
			Expect(err).NotTo(HaveOccurred())
			Expect(vals.GetOrDefault("Name", "")).To(Equal("dev"))

			foundIface := tc.FindFieldForInterface[BeamConditional](scoped)
			Expect(foundIface).NotTo(BeNil())
			Expect(foundIface.Type).To(Equal(reflect.TypeFor[ConditionalOnProfile]()))

			foundFields := tc.FindFieldsForInterface[BeamConditional](scoped)
			Expect(foundFields).To(HaveLen(1))
			Expect(foundFields[0].Tag).To(Equal(reflect.StructTag(`Name:"dev"`)))

			// Non-matching lookups return nil / empty
			Expect(tc.FindFieldWithAnnotation[ConditionalOnProperty](scoped)).To(BeNil())
			Expect(tc.FindFieldForInterface[BeamAttribute](scoped)).To(BeNil())
			Expect(tc.FindFieldsForInterface[BeamAttribute](scoped)).To(BeEmpty())
		})
	})
})
