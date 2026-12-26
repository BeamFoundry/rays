package core_test

import (
	"reflect"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type testCloneModes struct {
	AUTO, DEEP, NONE Enum[testCloneModes]
}

type testCloneMode = Enum[testCloneModes]

var testCloneModeValues = testCloneMode{}.New()

type Cacheable interface {
	_Cacheable()
}

type CustomCacheable interface {
	Cacheable
	_CustomCacheable()
}

type MarkerOnly interface {
	_MarkerOnly()
}

type CacheableSpec struct {
	Name      string `validate:"required"`
	L2        string
	TTL       time.Duration `validate:"gte=0"`
	CloneMode testCloneMode
	TxAware   bool
}

type CacheMethodSpec struct {
	Retries  *int
	FlagPtr  *bool
	Mode     *testCloneMode
	AliasKey string `alias:"Key,Name"`
	Tags     []string
	RawKey   []byte
	TTL      time.Duration `validate:"gte=0"`
	CacheNil bool
	L1Only   bool
}

type CacheEvictSpec struct {
	Key string `alias:"_"`
	All bool
}

type SingleValueSpec struct {
	Value string `validate:"required"`
}

type mapTagConfigProvider struct {
	values map[string]string
	subs   map[string]func(dst any) Error
	errOn  map[string]Error
}

func (m *mapTagConfigProvider) GetConfigValue(path string) (value string, found bool, err Error) {
	if lookupErr, ok := m.errOn[path]; ok {
		return "", false, lookupErr
	}
	v, ok := m.values[path]
	return v, ok, nil
}

func (m *mapTagConfigProvider) UnmarshalSubConfig(path string, dst any) Error {
	if err, ok := m.errOn[path]; ok {
		return err
	}
	fn, ok := m.subs[path]
	if !ok {
		return NewError("KeyNotFoundError", "Key not found", "key", path)
	}
	return fn(dst)
}

type stubStructValidator struct {
	err    Error
	called int
}

func (s *stubStructValidator) ValidateStruct(_ any) Error {
	s.called++
	return s.err
}

var _ = Describe("Tag Parsing & Struct Binding", func() {
	Describe("ParseAtTag", func() {
		It("parses multiple member annotations, nested placeholders, quotes, and escapes", func() {
			parsed, err := ParseAtTag(`Cache{TTL=2m,CacheNil=true,Tags='a,b,c',Filter=status=active,Note=hello\,world},Cache${app.cache.users}{L1Only,Key=${app.key:foo,bar}},CacheSkip,Qualifier{${app.q:gcp}}`)
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(HaveLen(4))

			Expect(parsed[0].Name).To(Equal("Cache"))
			Expect(parsed[0].ConfigPath).To(BeEmpty())
			Expect(parsed[0].HasBraces).To(BeTrue())
			Expect(parsed[0].RawBody).To(Equal(`TTL=2m,CacheNil=true,Tags='a,b,c',Filter=status=active,Note=hello\,world`))
			Expect(parsed[0].Entries).To(Equal([]ParsedAtEntry{
				{Key: "TTL", Value: "2m", HasValue: true},
				{Key: "CacheNil", Value: "true", HasValue: true},
				{Key: "Tags", Value: "a,b,c", HasValue: true},
				{Key: "Filter", Value: "status=active", HasValue: true},
				{Key: "Note", Value: "hello,world", HasValue: true},
			}))

			Expect(parsed[1].Name).To(Equal("Cache"))
			Expect(parsed[1].ConfigPath).To(Equal("app.cache.users"))
			Expect(parsed[1].HasBraces).To(BeTrue())
			Expect(parsed[1].Entries).To(Equal([]ParsedAtEntry{
				{Value: "L1Only", HasValue: false},
				{Key: "Key", Value: "${app.key:foo,bar}", HasValue: true},
			}))

			Expect(parsed[2].Name).To(Equal("CacheSkip"))
			Expect(parsed[2].ConfigPath).To(BeEmpty())
			Expect(parsed[2].HasBraces).To(BeFalse())
			Expect(parsed[2].Entries).To(BeEmpty())

			Expect(parsed[3].Name).To(Equal("Qualifier"))
			Expect(parsed[3].Entries).To(Equal([]ParsedAtEntry{
				{Value: "${app.q:gcp}", HasValue: false},
			}))
		})

		It("handles empty input, empty braces, and single-quoted standalone values", func() {
			parsed, err := ParseAtTag("   ")
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(BeEmpty())

			parsed, err = ParseAtTag(`Empty{},Quoted{'a,b\'c'}`)
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(HaveLen(2))
			Expect(parsed[0].HasBraces).To(BeTrue())
			Expect(parsed[0].Entries).To(BeEmpty())
			Expect(parsed[1].Entries).To(Equal([]ParsedAtEntry{
				{Value: "a,b'c", HasValue: false},
			}))
		})

		It("rejects malformed @ tag syntax", func() {
			invalid := []string{
				`123Bad`,
				`Cache{TTL=2m`,
				`Cache{TTL=2m,}`,
				`Cache{,TTL=2m}`,
				`Cache{=2m}`,
				`Cache{TTL='unclosed}`,
				`Cache{TTL='esc\`,
				`Cache{TTL=abc\`,
				`Cache{TTL=${unclosed}`,
				`Cache${unclosed`,
				`Cache${}`,
				`Cache${a.b:default}`,
				`Cache{TTL=1m},`,
				`Cache{TTL=1m} Extra`,
				`Cache{TTL='a'junk}`,
			}
			for _, raw := range invalid {
				_, err := ParseAtTag(raw)
				Expect(err).To(HaveOccurred(), "expected error for %q", raw)
			}
		})
	})

	Describe("ParseStructAtTag", func() {
		It("extracts config object placeholder and inline overrides", func() {
			cfgPath, entries, err := ParseStructAtTag(`${config.cache},TTL=5m,TxAware`)
			Expect(err).NotTo(HaveOccurred())
			Expect(cfgPath).To(Equal("config.cache"))
			Expect(entries).To(Equal([]ParsedAtEntry{
				{Key: "TTL", Value: "5m", HasValue: true},
				{Value: "TxAware", HasValue: false},
			}))

			// Placeholder with :default is treated as a scalar entry, not a config object.
			cfgPath, entries, err = ParseStructAtTag(`${app.name:users}`)
			Expect(err).NotTo(HaveOccurred())
			Expect(cfgPath).To(BeEmpty())
			Expect(entries).To(Equal([]ParsedAtEntry{
				{Value: "${app.name:users}", HasValue: false},
			}))
		})

		It("rejects multiple config object placeholders or empty placeholders", func() {
			_, _, err := ParseStructAtTag(`${a.b},${c.d}`)
			Expect(err).To(HaveOccurred())

			_, _, err = ParseStructAtTag(`${}`)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("BindAnnotation, BindAnnotationForInterface, and BindField", func() {
		It("binds direct struct tags on an embedded marker interface (rays-cache example)", func() {
			type UserRepository struct {
				Cacheable `Name:"users" TTL:"5m" L2:"redis:primary" TxAware:"true" CloneMode:"AUTO"`
			}

			spec := &CacheableSpec{}
			present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*UserRepository](), spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.Name).To(Equal("users"))
			Expect(spec.TTL).To(Equal(5 * time.Minute))
			Expect(spec.L2).To(Equal("redis:primary"))
			Expect(spec.TxAware).To(BeTrue())
			Expect(spec.CloneMode).To(Equal(testCloneModeValues.AUTO))
		})

		It("supports @ shorthand syntax and bool omission on struct markers", func() {
			type UserRepository struct {
				Cacheable `@:"Name=users,TTL=2m,TxAware,CloneMode=DEEP"`
			}

			spec := &CacheableSpec{}
			present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*UserRepository](), spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.Name).To(Equal("users"))
			Expect(spec.TTL).To(Equal(2 * time.Minute))
			Expect(spec.TxAware).To(BeTrue())
			Expect(spec.CloneMode).To(Equal(testCloneModeValues.DEEP))
		})

		It("supports empty direct bool tag as true and preserves pre-populated defaults when omitted", func() {
			type UserRepository struct {
				Cacheable `Name:"users" TxAware:""`
			}

			spec := &CacheableSpec{
				TTL:       3 * time.Minute,
				L2:        "redis:default",
				CloneMode: testCloneModeValues.NONE,
			}
			present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*UserRepository](), spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.Name).To(Equal("users"))
			Expect(spec.TTL).To(Equal(3 * time.Minute))
			Expect(spec.L2).To(Equal("redis:default"))
			Expect(spec.TxAware).To(BeTrue())
			Expect(spec.CloneMode).To(Equal(testCloneModeValues.NONE))
		})

		It("binds via BindAnnotationForInterface for derived marker interfaces", func() {
			type CustomRepo struct {
				CustomCacheable `Name:"orders" TTL:"1m"`
			}

			spec := &CacheableSpec{}
			present, err := DefaultTypeCache.BindAnnotationForInterface[Cacheable](reflect.TypeFor[*CustomRepo](), spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.Name).To(Equal("orders"))
			Expect(spec.TTL).To(Equal(time.Minute))
		})

		It("returns (false, nil) without validating when the marker annotation is absent", func() {
			type PlainRepo struct{}

			spec := &CacheableSpec{} // Name is required, but must not be validated when absent.
			present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*PlainRepo](), spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeFalse())

			present, err = DefaultTypeCache.BindField(nil, spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeFalse())
		})

		It("supports marker-only nil targets and rejects unexpected tags", func() {
			type CleanHost struct {
				MarkerOnly
			}
			type TaggedHost struct {
				MarkerOnly `Name:"unexpected"`
			}

			present, err := DefaultTypeCache.BindAnnotation[MarkerOnly](reflect.TypeFor[*CleanHost](), nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())

			present, err = DefaultTypeCache.BindAnnotation[MarkerOnly](reflect.TypeFor[*TaggedHost](), nil)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
		})

		It("resolves direct config object placeholders and applies inline/direct overrides before validating", func() {
			provider := &mapTagConfigProvider{
				values: map[string]string{
					"app.cache.l2": "redis:override",
				},
				subs: map[string]func(dst any) Error{
					"config.cache": func(dst any) Error {
						s := dst.(*CacheableSpec)
						s.Name = "from-config"
						s.TTL = 10 * time.Minute
						s.L2 = "redis:primary"
						s.TxAware = true
						return nil
					},
				},
			}
			tc := NewTypeCache(WithTagConfigProvider(provider))

			type RepoWithDirectOverride struct {
				Cacheable `@:"${config.cache}" TTL:"2m" L2:"${app.cache.l2}"`
			}

			spec := &CacheableSpec{}
			present, err := tc.BindAnnotation[Cacheable](reflect.TypeFor[*RepoWithDirectOverride](), spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.Name).To(Equal("from-config"))
			Expect(spec.TTL).To(Equal(2 * time.Minute))
			Expect(spec.L2).To(Equal("redis:override"))
			Expect(spec.TxAware).To(BeTrue())

			type RepoWithInlineOverride struct {
				Cacheable `@:"${config.cache},TTL=30s,TxAware=false"`
			}

			spec2 := &CacheableSpec{}
			present, err = tc.BindAnnotation[Cacheable](reflect.TypeFor[*RepoWithInlineOverride](), spec2)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec2.Name).To(Equal("from-config"))
			Expect(spec2.TTL).To(Equal(30 * time.Second))
			Expect(spec2.TxAware).To(BeFalse())
		})

		It("rejects duplicate keys across @ shorthand and direct struct tags", func() {
			type ConflictingRepo struct {
				Cacheable `@:"Name=a" Name:"b"`
			}

			spec := &CacheableSpec{}
			present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*ConflictingRepo](), spec)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
		})

		It("validates bound structs automatically with fallback English validator and custom validators", func() {
			type MissingRequired struct {
				Cacheable `TTL:"5m"`
			}

			spec := &CacheableSpec{}
			present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*MissingRequired](), spec)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(ContainSubstring("name"))

			customVal := &stubStructValidator{err: NewError("ValidationError", "custom fail")}
			tc := NewTypeCache(WithTagStructValidator(customVal))
			present, err = tc.BindAnnotation[Cacheable](reflect.TypeFor[*MissingRequired](), &CacheableSpec{Name: "ok"})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Message()).To(Equal("custom fail"))
			Expect(customVal.called).To(Equal(1))
		})
	})

	Describe("BindMember", func() {
		It("binds all rays-cache repository member annotations", func() {
			type UserRepository struct {
				FindByEmail  func(string) Optional[*string] `@:"Cache{TTL=2m,CacheNil=true}"`
				FindByRole   func(string) []*string         `@:"Cache{TTL=30s,L1Only}"`
				LiveCount    func() int64                   `@:"CacheSkip"`
				EvictByEmail func(string) Error             `@:"CacheEvict{Key=findByEmail}"`
				ResetAll     func() Error                   `@:"CacheEvict{All=true}"`
				MultiEvict   func(string) Error             `@:"CacheEvict{findByEmail},CacheEvict{Key=findByRole,All}"`
			}

			rt := reflect.TypeFor[UserRepository]()

			f1, _ := rt.FieldByName("FindByEmail")
			var c1 CacheMethodSpec
			present, err := DefaultTypeCache.BindMember(&f1, "Cache", &c1)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(c1.TTL).To(Equal(2 * time.Minute))
			Expect(c1.CacheNil).To(BeTrue())
			Expect(c1.L1Only).To(BeFalse())

			f2, _ := rt.FieldByName("FindByRole")
			var c2 CacheMethodSpec
			present, err = DefaultTypeCache.BindMember(&f2, "Cache", &c2)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(c2.TTL).To(Equal(30 * time.Second))
			Expect(c2.L1Only).To(BeTrue())
			Expect(c2.CacheNil).To(BeFalse())

			f3, _ := rt.FieldByName("LiveCount")
			present, err = DefaultTypeCache.BindMember(&f3, "CacheSkip", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			present, err = DefaultTypeCache.BindMember(&f3, "Cache", &CacheMethodSpec{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeFalse())

			f4, _ := rt.FieldByName("EvictByEmail")
			var e4 CacheEvictSpec
			present, err = DefaultTypeCache.BindMember(&f4, "CacheEvict", &e4)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(e4.Key).To(Equal("findByEmail"))
			Expect(e4.All).To(BeFalse())

			f5, _ := rt.FieldByName("ResetAll")
			var e5 CacheEvictSpec
			present, err = DefaultTypeCache.BindMember(&f5, "CacheEvict", &e5)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(e5.All).To(BeTrue())

			f6, _ := rt.FieldByName("MultiEvict")
			var evicts []CacheEvictSpec
			present, err = DefaultTypeCache.BindMember(&f6, "CacheEvict", &evicts)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(evicts).To(HaveLen(2))
			Expect(evicts[0]).To(Equal(CacheEvictSpec{Key: "findByEmail", All: false}))
			Expect(evicts[1]).To(Equal(CacheEvictSpec{Key: "findByRole", All: true}))

			var evictPtrs []*CacheEvictSpec
			present, err = DefaultTypeCache.BindMember(&f6, "CacheEvict", &evictPtrs)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(evictPtrs).To(HaveLen(2))
			Expect(*evictPtrs[0]).To(Equal(CacheEvictSpec{Key: "findByEmail"}))

			// Single struct target rejects repeated annotations.
			var single CacheEvictSpec
			present, err = DefaultTypeCache.BindMember(&f6, "CacheEvict", &single)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
		})

		It("supports pointers, slices, []byte, enums, aliases, and single-value shorthand", func() {
			type host struct {
				Fn func() `@:"Cache{TTL=1m,Tags='alpha, beta, gamma',Retries=3,FlagPtr,Mode=DEEP,RawKey=hello,Name=aliased},Qual{gcp}"`
			}

			f, _ := reflect.TypeFor[host]().FieldByName("Fn")
			var spec CacheMethodSpec
			present, err := DefaultTypeCache.BindMember(&f, "Cache", &spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.TTL).To(Equal(time.Minute))
			Expect(spec.Tags).To(Equal([]string{"alpha", "beta", "gamma"}))
			Expect(spec.Retries).NotTo(BeNil())
			Expect(*spec.Retries).To(Equal(3))
			Expect(spec.FlagPtr).NotTo(BeNil())
			Expect(*spec.FlagPtr).To(BeTrue())
			Expect(spec.Mode).NotTo(BeNil())
			Expect(*spec.Mode).To(Equal(testCloneModeValues.DEEP))
			Expect(spec.RawKey).To(Equal([]byte("hello")))
			Expect(spec.AliasKey).To(Equal("aliased"))

			var single SingleValueSpec
			present, err = DefaultTypeCache.BindMember(&f, "Qual", &single)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(single.Value).To(Equal("gcp"))
		})

		It("supports placeholder interpolation with :default, colons in defaults, and direct config objects", func() {
			provider := &mapTagConfigProvider{
				values: map[string]string{
					"app.env":       "prod",
					"app.cache.ttl": "45s",
					"[a:b].c":       "bracketed-val",
				},
				subs: map[string]func(dst any) Error{
					"app.cache.method": func(dst any) Error {
						s := dst.(*CacheMethodSpec)
						s.TTL = 5 * time.Minute
						s.CacheNil = true
						return nil
					},
				},
			}
			tc := NewTypeCache(WithTagConfigProvider(provider))

			type host struct {
				Fn func() `@:"Cache${app.cache.method}{TTL=${app.cache.ttl},AliasKey=cache-${app.env}-${app.missing:redis:primary}-${[a:b].c}}"`
			}

			f, _ := reflect.TypeFor[host]().FieldByName("Fn")
			var spec CacheMethodSpec
			present, err := tc.BindMember(&f, "Cache", &spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.TTL).To(Equal(45 * time.Second))
			Expect(spec.CacheNil).To(BeTrue())
			Expect(spec.AliasKey).To(Equal("cache-prod-redis:primary-bracketed-val"))
		})

		It("errors on missing config key without default, missing config section, unknown keys, and unexported target fields", func() {
			tc := NewTypeCache(WithTagConfigProvider(&mapTagConfigProvider{}))

			type missingKeyHost struct {
				Fn func() `@:"Cache{TTL=${missing.ttl}}"`
			}
			f1, _ := reflect.TypeFor[missingKeyHost]().FieldByName("Fn")
			present, err := tc.BindMember(&f1, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			type missingSectionHost struct {
				Fn func() `@:"Cache${missing.section}"`
			}
			f2, _ := reflect.TypeFor[missingSectionHost]().FieldByName("Fn")
			present, err = tc.BindMember(&f2, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("KeyNotFoundError"))

			type unknownKeyHost struct {
				Fn func() `@:"Cache{DoesNotExist=1}"`
			}
			f3, _ := reflect.TypeFor[unknownKeyHost]().FieldByName("Fn")
			present, err = tc.BindMember(&f3, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			type missingNonBoolValHost struct {
				Fn func() `@:"Cache{TTL}"`
			}
			f4, _ := reflect.TypeFor[missingNonBoolValHost]().FieldByName("Fn")
			present, err = tc.BindMember(&f4, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			type markerWithArgsHost struct {
				Fn func() `@:"CacheSkip{Reason=x}"`
			}
			f5, _ := reflect.TypeFor[markerWithArgsHost]().FieldByName("Fn")
			present, err = tc.BindMember(&f5, "CacheSkip", nil)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			// Unexported fields in target struct (and nested structs) are rejected.
			type privateFieldSpec struct {
				Name   string
				hidden bool //nolint:unused // Intentionally unexported to verify rejection
			}
			type nestedPrivateInner struct {
				secret string //nolint:unused // Intentionally unexported to verify rejection
			}
			type nestedPrivateSpec struct {
				Inner nestedPrivateInner
			}
			_, err = tc.BindMember(&f1, "Cache", &privateFieldSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			_, err = tc.BindMember(&f1, "Cache", &nestedPrivateSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Non-pointer and empty name rejected.
			_, err = tc.BindMember(&f1, "Cache", CacheMethodSpec{})
			Expect(err).To(HaveOccurred())
			_, err = tc.BindMember(&f1, "", &CacheMethodSpec{})
			Expect(err).To(HaveOccurred())

			// Anonymous marker interface fields with struct-level @ tags are ignored by BindMember.
			type repoWithMarker struct {
				Cacheable `@:"${config.cache}"`
			}
			markerField, _ := reflect.TypeFor[repoWithMarker]().FieldByName("Cacheable")
			present, err = tc.BindMember(&markerField, "Cache", &CacheMethodSpec{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeFalse())
		})

		It("handles recursive slice, map, and pointer types without stack overflow while still checking nested structs", func() {
			type LoopSlice []LoopSlice
			type LoopMap map[string]LoopMap
			type LoopPtr *LoopPtr
			type ExportedNested struct {
				MaxEntries int
			}
			type RecursiveSpec struct {
				Map    LoopMap
				Ptr    LoopPtr
				Slices LoopSlice
				Nested ExportedNested
			}
			type host struct {
				Fn func() `@:"Cache"`
			}

			f, _ := reflect.TypeFor[host]().FieldByName("Fn")
			spec := &RecursiveSpec{}
			present, err := DefaultTypeCache.BindMember(&f, "Cache", spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())

			// A nested struct with an unexported field alongside recursive composite types is still rejected.
			type badNested struct {
				hidden string //nolint:unused // Intentionally unexported to verify rejection
			}
			type BadRecursiveSpec struct {
				Bad    badNested
				Slices LoopSlice
			}
			_, err = DefaultTypeCache.BindMember(&f, "Cache", &BadRecursiveSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))
		})

		It("reports exported config keys in fallback validation errors (config > private > lowerCamelCase)", func() {
			type keySpec struct {
				Name       string `config:"cacheName" private:"legacyName" validate:"required"`
				MaxEntries int    `validate:"gte=1"`
			}
			type host struct {
				Fn func() `@:"Cache"`
			}

			f, _ := reflect.TypeFor[host]().FieldByName("Fn")
			present, err := DefaultTypeCache.BindMember(&f, "Cache", &keySpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(ContainSubstring("cacheName"))
			Expect(err.Message()).NotTo(ContainSubstring("legacyName"))
			Expect(err.Message()).To(ContainSubstring("maxEntries"))
		})
	})

	Describe("TypeCache.Parse placeholder resolution", func() {
		It("resolves ${path} and ${path:default} automatically via TagConfigProvider in Parse", func() {
			provider := &mapTagConfigProvider{
				values: map[string]string{
					"app.job.name":    "billing-sync",
					"app.job.timeout": "3s",
				},
			}
			tc := NewTypeCache(WithTagConfigProvider(provider))

			type host struct {
				sampleMultiAnnotation `Name:"${app.job.name}" Enabled:"${app.job.enabled:true}" Timeout:"${app.job.timeout}"`
			}

			vals, err := tc.Parse[sampleMultiAnnotation](reflect.TypeFor[*host]())
			Expect(err).NotTo(HaveOccurred())
			Expect(vals.Present()).To(BeTrue())
			Expect(vals.GetOrDefault("Name", "")).To(Equal("billing-sync"))
			Expect(vals.GetOrDefault("Enabled", false)).To(BeTrue())
			Expect(vals.GetOrDefault("Timeout", time.Duration(0))).To(Equal(3 * time.Second))
		})
	})
})
