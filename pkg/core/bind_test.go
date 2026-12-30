package core_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/services"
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

type stubServiceConfigProvider struct {
	getFn       func(path string) (string, error)
	unmarshalFn func(path string, dst any) error
}

func (s *stubServiceConfigProvider) GetConfigValue(path string) (string, error) {
	return s.getFn(path)
}

func (s *stubServiceConfigProvider) UnmarshalSubConfig(path string, dst any) error {
	return s.unmarshalFn(path, dst)
}

type stubServiceStructValidator struct {
	validateFn func(dst any) error
}

func (s *stubServiceStructValidator) ValidateStruct(dst any) error {
	return s.validateFn(dst)
}

type customTextSlice []string

func (c *customTextSlice) UnmarshalText(text []byte) error {
	*c = strings.Split(string(text), "|")
	return nil
}

type privateRootTextUnmarshaler struct {
	Visible string
	secret  string //nolint:unused // Intentionally unexported to verify root TextUnmarshaler still enforces exported fields
}

func (p *privateRootTextUnmarshaler) UnmarshalText(text []byte) error {
	p.Visible = string(text)
	return nil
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

			parsed, err = ParseAtTag(`Empty{}, Quoted{'a,b\'c'}, Spaced{ TTL= '1m' , L1Only }, Escaped{hello\,world}`)
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(HaveLen(4))
			Expect(parsed[0].HasBraces).To(BeTrue())
			Expect(parsed[0].Entries).To(BeEmpty())
			Expect(parsed[1].Entries).To(Equal([]ParsedAtEntry{
				{Value: "a,b'c", HasValue: false},
			}))
			Expect(parsed[2].Entries).To(Equal([]ParsedAtEntry{
				{Key: "TTL", Value: "1m", HasValue: true},
				{Value: "L1Only", HasValue: false},
			}))
			Expect(parsed[3].Entries).To(Equal([]ParsedAtEntry{
				{Value: "hello,world", HasValue: false},
			}))
		})

		It("rejects malformed @ tag syntax", func() {
			invalid := []string{
				`123Bad`,
				`Cache{`,
				`Cache{TTL=2m`,
				`Cache{TTL=2m,}`,
				`Cache{,TTL=2m}`,
				`Cache{=2m}`,
				`Cache{TTL='unclosed}`,
				`Cache{'unclosed}`,
				`Cache{TTL='esc\`,
				`Cache{TTL=abc\`,
				`Cache{abc\`,
				`Cache{\ }`,
				`Cache{\ ,TTL=1m}`,
				`Cache{TTL=${unclosed}`,
				`Cache{TTL=${unclosed`,
				`Cache{${unclosed`,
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
			cfgPath, entries, err := ParseStructAtTag("")
			Expect(err).NotTo(HaveOccurred())
			Expect(cfgPath).To(BeEmpty())
			Expect(entries).To(BeEmpty())

			cfgPath, entries, err = ParseStructAtTag(`${config.cache},TTL=5m,TxAware`)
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

		It("rejects multiple config object placeholders, empty placeholders, or malformed entries", func() {
			_, _, err := ParseStructAtTag(`${a.b},${c.d}`)
			Expect(err).To(HaveOccurred())

			_, _, err = ParseStructAtTag(`${}`)
			Expect(err).To(HaveOccurred())

			_, _, err = ParseStructAtTag(`Name='unclosed`)
			Expect(err).To(HaveOccurred())

			for _, raw := range []string{
				`'unclosed`,
				`TTL='esc\`,
				`abc\`,
				`TTL=abc\`,
				`${unclosed`,
				`TTL=${unclosed`,
			} {
				_, _, err = ParseStructAtTag(raw)
				Expect(err).To(HaveOccurred(), "expected error for %q", raw)
			}
		})
	})

	Describe("ParseAtTagRaw", func() {
		It("preserves opaque brace payloads verbatim while respecting quotes, escapes, nested braces, and placeholders", func() {
			parsed, err := ParseAtTagRaw(`Inject,Qualifier{east,},Qualifier{=blue},Qualifier{o'brien},Qualifier{tenant{blue}},Note{a\}b},Quoted{Note='}'},Dyn{${app.q:east,}}`)
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(HaveLen(8))
			Expect(parsed[1].RawBody).To(Equal("east,"))
			Expect(parsed[2].RawBody).To(Equal("=blue"))
			Expect(parsed[3].RawBody).To(Equal("o'brien"))
			Expect(parsed[4].RawBody).To(Equal("tenant{blue}"))
			Expect(parsed[5].RawBody).To(Equal(`a\}b`))
			Expect(parsed[6].RawBody).To(Equal(`Note='}'`))
			Expect(parsed[7].RawBody).To(Equal(`${app.q:east,}`))

			// Escaped trailing whitespace and second '=' followed by apostrophe inside unquoted values.
			parsedEntries, err := ParseAtTag(`Cache{Key=abc\ },Filter{Key=status='open}`)
			Expect(err).NotTo(HaveOccurred())
			Expect(parsedEntries).To(HaveLen(2))
			Expect(parsedEntries[0].Entries).To(Equal([]ParsedAtEntry{
				{Key: "Key", Value: "abc", HasValue: true},
			}))
			Expect(parsedEntries[1].Entries).To(Equal([]ParsedAtEntry{
				{Key: "Key", Value: "status='open", HasValue: true},
			}))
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
					`[a\]b:c]`:      "escaped-right-val",
					`[a\[b\]:c]`:    "escaped-both-val",
					`[a\\]`:         "escaped-slash-val",
				},
				subs: map[string]func(dst any) Error{
					"app.cache.method": func(dst any) Error {
						s := dst.(*CacheMethodSpec)
						s.TTL = 5 * time.Minute
						s.CacheNil = true
						return nil
					},
					`[a\[b\]].cache`: func(dst any) Error {
						s := dst.(*CacheMethodSpec)
						s.TTL = 2 * time.Minute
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

			type escapedHost struct {
				Fn func() `@:"Cache${[a\\[b\\]].cache}{AliasKey=${[a\\]b:c]:fb1}-${[a\\[b\\]:c]:fb2}-${[a\\\\]:fb3}-${[missing\\]k:c]:def:val}}"`
			}
			fEsc, _ := reflect.TypeFor[escapedHost]().FieldByName("Fn")
			var escSpec CacheMethodSpec
			present, err = tc.BindMember(&fEsc, "Cache", &escSpec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(escSpec.TTL).To(Equal(2 * time.Minute))
			Expect(escSpec.AliasKey).To(Equal("escaped-right-val-escaped-both-val-escaped-slash-val-def:val"))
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

		It("rejects root TextUnmarshaler structs with unexported fields while keeping nested leaf TextUnmarshaler fields exempt", func() {
			type host struct {
				Fn func() `@:"Cache"`
			}
			f, _ := reflect.TypeFor[host]().FieldByName("Fn")

			// Root struct with unexported field must fail even though it implements encoding.TextUnmarshaler.
			_, err := DefaultTypeCache.BindMember(&f, "Cache", &privateRootTextUnmarshaler{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// time.Time itself as a root binding target has unexported fields and must also be rejected.
			_, err = DefaultTypeCache.BindMember(&f, "Cache", &time.Time{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			// Nested time.Time (leaf TextUnmarshaler) remains allowed.
			type nestedTimeSpec struct {
				At time.Time
			}
			present, err := DefaultTypeCache.BindMember(&f, "Cache", &nestedTimeSpec{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
		})

		It("detects recursive pointer and slice types during string conversion while preserving empty recursive slices", func() {
			type LoopPtr *LoopPtr
			type LoopSlice []LoopSlice
			type recursiveConvertSpec struct {
				Ptr    LoopPtr
				Slices LoopSlice
			}

			type emptySliceHost struct {
				Fn func() `@:"Cache{Slices=''}"`
			}
			fEmpty, _ := reflect.TypeFor[emptySliceHost]().FieldByName("Fn")
			spec := &recursiveConvertSpec{}
			present, err := DefaultTypeCache.BindMember(&fEmpty, "Cache", spec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(spec.Slices).To(BeEmpty())

			type nonEmptyPtrHost struct {
				Fn func() `@:"Cache{Ptr=abc}"`
			}
			fPtr, _ := reflect.TypeFor[nonEmptyPtrHost]().FieldByName("Fn")
			present, err = DefaultTypeCache.BindMember(&fPtr, "Cache", &recursiveConvertSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
			Expect(err.Message()).To(Equal("Failed to convert annotation value"))

			type nonEmptySliceHost struct {
				Fn func() `@:"Cache{Slices=abc}"`
			}
			fSlice, _ := reflect.TypeFor[nonEmptySliceHost]().FieldByName("Fn")
			present, err = DefaultTypeCache.BindMember(&fSlice, "Cache", &recursiveConvertSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
			Expect(err.Message()).To(Equal("Failed to convert annotation value"))
		})

		It("covers schema validation, conversion, placeholder, and target-validation edge cases", func() {
			// Schema validation edge cases: alias colliding with later field name, empty alias segments,
			// multiple '_' aliases, duplicate aliases, map with unexported struct key, self-referential struct,
			// and deeply nested private struct.
			type host struct {
				Plain func()
				Fn    func() `@:"Cache"`
				Bad   func() `@:"Cache{unclosed"`
				DupM  func() `@:"CacheSkip,CacheSkip"`
			}
			rt := reflect.TypeFor[host]()
			fFn, _ := rt.FieldByName("Fn")
			fPlain, _ := rt.FieldByName("Plain")
			fBad, _ := rt.FieldByName("Bad")
			fDupM, _ := rt.FieldByName("DupM")

			type aliasCollidesFieldName struct {
				First  string `alias:"Second"`
				Second string
			}
			_, err := DefaultTypeCache.BindMember(&fFn, "Cache", &aliasCollidesFieldName{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationSchemaError"))

			type emptyAliasSegment struct {
				Value string `alias:"Key,,Name"`
			}
			present, err := DefaultTypeCache.BindMember(&fFn, "Cache", &emptyAliasSegment{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())

			type multipleDefaultAlias struct {
				A string `alias:"_"`
				B string `alias:"_"`
			}
			_, err = DefaultTypeCache.BindMember(&fFn, "Cache", &multipleDefaultAlias{})
			Expect(err).To(HaveOccurred())

			type duplicateAlias struct {
				A string `alias:"Dup"`
				B string `alias:"Dup"`
			}
			_, err = DefaultTypeCache.BindMember(&fFn, "Cache", &duplicateAlias{})
			Expect(err).To(HaveOccurred())

			type badKeyStruct struct {
				secret string //nolint:unused // Intentionally unexported to test map key schema check
			}
			type mapWithBadKey struct {
				M map[badKeyStruct]string
			}
			_, err = DefaultTypeCache.BindMember(&fFn, "Cache", &mapWithBadKey{})
			Expect(err).To(HaveOccurred())

			type selfRefNode struct {
				Next *selfRefNode
			}
			present, err = DefaultTypeCache.BindMember(&fFn, "Cache", &selfRefNode{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())

			type deepPrivateInner struct {
				secret string //nolint:unused // Intentionally unexported to test recursive nested check
			}
			type deepPrivateMiddle struct {
				Inner deepPrivateInner
			}
			type deepPrivateOuter struct {
				Mid deepPrivateMiddle
			}
			_, err = DefaultTypeCache.BindMember(&fFn, "Cache", &deepPrivateOuter{})
			Expect(err).To(HaveOccurred())

			// Target validation edge cases on BindMember, BindAnnotation, BindAnnotationForInterface, BindField.
			var stringSlice []string
			_, err = DefaultTypeCache.BindMember(&fFn, "Cache", &stringSlice)
			Expect(err).To(HaveOccurred())
			var scalar int
			_, err = DefaultTypeCache.BindMember(&fFn, "Cache", &scalar)
			Expect(err).To(HaveOccurred())

			present, err = DefaultTypeCache.BindMember(&fPlain, "Cache", &CacheMethodSpec{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeFalse())

			present, err = DefaultTypeCache.BindMember(&fBad, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeFalse())
			Expect(err).To(HaveOccurred())

			present, err = DefaultTypeCache.BindMember(&fDupM, "CacheSkip", nil)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			_, err = DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeFor[*host](), CacheableSpec{})
			Expect(err).To(HaveOccurred())
			_, err = DefaultTypeCache.BindAnnotationForInterface[Cacheable](reflect.TypeFor[*host](), CacheableSpec{})
			Expect(err).To(HaveOccurred())
			present, err = DefaultTypeCache.BindAnnotationForInterface[Cacheable](reflect.TypeFor[*host](), &CacheableSpec{})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeFalse())
			_, err = DefaultTypeCache.BindField(&fFn, CacheableSpec{})
			Expect(err).To(HaveOccurred())

			// BindField malformed Go struct tag, duplicate @ tags, and invalid struct @ tag.
			badGoTagField := reflect.StructField{Name: "Cacheable", Type: reflect.TypeFor[Cacheable](), Tag: reflect.StructTag(`Name:"unclosed`)}
			present, err = DefaultTypeCache.BindField(&badGoTagField, &CacheableSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			dupAtTagField := reflect.StructField{Name: "Cacheable", Type: reflect.TypeFor[Cacheable](), Tag: reflect.StructTag(`@:"Name=a" @:"Name=b"`)}
			present, err = DefaultTypeCache.BindField(&dupAtTagField, &CacheableSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			badStructAtField := reflect.StructField{Name: "Cacheable", Type: reflect.TypeFor[Cacheable](), Tag: reflect.StructTag(`@:"${a},${b}"`)}
			present, err = DefaultTypeCache.BindField(&badStructAtField, &CacheableSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			// Conversion edge cases: TextUnmarshaler slice, empty slice, pointer conversion error, slice element conversion error,
			// duplicate bare bool, unknown bare entry, and slice-of-structs element error.
			type convSpec struct {
				Retries *int
				Custom  customTextSlice
				Tags    []string
				Nums    []int
				L1Only  bool
			}
			type convHost struct {
				OK          func() `@:"Cache{Custom='a|b|c',Tags=''}"`
				BadPtr      func() `@:"Cache{Retries=notanint}"`
				BadSlice    func() `@:"Cache{Nums='1,bad'}"`
				DupBool     func() `@:"Cache{L1Only,L1Only}"`
				UnknownBare func() `@:"Cache{UnknownBare}"`
				BadMulti    func() `@:"Cache{Nums='1,bad'},Cache{Tags='a'}"`
			}
			crt := reflect.TypeFor[convHost]()

			fOK, _ := crt.FieldByName("OK")
			var cs convSpec
			present, err = DefaultTypeCache.BindMember(&fOK, "Cache", &cs)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect([]string(cs.Custom)).To(Equal([]string{"a", "b", "c"}))
			Expect(cs.Tags).To(BeEmpty())

			fBadPtr, _ := crt.FieldByName("BadPtr")
			present, err = DefaultTypeCache.BindMember(&fBadPtr, "Cache", &convSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			fBadSlice, _ := crt.FieldByName("BadSlice")
			present, err = DefaultTypeCache.BindMember(&fBadSlice, "Cache", &convSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			fDupBool, _ := crt.FieldByName("DupBool")
			present, err = DefaultTypeCache.BindMember(&fDupBool, "Cache", &convSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			fUnknownBare, _ := crt.FieldByName("UnknownBare")
			present, err = DefaultTypeCache.BindMember(&fUnknownBare, "Cache", &convSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			fBadMulti, _ := crt.FieldByName("BadMulti")
			var multiSpecs []convSpec
			present, err = DefaultTypeCache.BindMember(&fBadMulti, "Cache", &multiSpecs)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			// BindMember ignores opaque bodies on unrelated annotations and validates entries only on matches.
			type mixedOpaqueHost struct {
				WithOpaque     func() `@:"Inject,Qualifier{east,},Cache{TTL=2m},CacheSkip"`
				BadMatchSingle func() `@:"Inject,Qualifier{=blue},Cache{TTL=2m,}"`
				BadMatchSlice  func() `@:"Cache{TTL=1m},Cache{TTL=2m,}"`
			}
			mort := reflect.TypeFor[mixedOpaqueHost]()

			fOpaque, _ := mort.FieldByName("WithOpaque")
			present, err = DefaultTypeCache.BindMember(&fOpaque, "CacheSkip", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())

			var opaqueCacheSpec CacheMethodSpec
			present, err = DefaultTypeCache.BindMember(&fOpaque, "Cache", &opaqueCacheSpec)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(opaqueCacheSpec.TTL).To(Equal(2 * time.Minute))

			fBadSingle, _ := mort.FieldByName("BadMatchSingle")
			present, err = DefaultTypeCache.BindMember(&fBadSingle, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			fBadSliceEntry, _ := mort.FieldByName("BadMatchSlice")
			var badSliceSpecs []CacheMethodSpec
			present, err = DefaultTypeCache.BindMember(&fBadSliceEntry, "Cache", &badSliceSpecs)
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))

			// Placeholder interpolation edge cases: trailing text, unclosed, empty, empty path, unclosed bracket, provider error.
			provider := &mapTagConfigProvider{
				values: map[string]string{"app.env": "prod"},
				errOn:  map[string]Error{"app.broken": NewError("LookupError", "boom")},
			}
			tc := NewTypeCache(WithTagConfigProvider(provider))

			resolved, err := tc.ResolveTagValue("${app.env}-suffix")
			Expect(err).NotTo(HaveOccurred())
			Expect(resolved).To(Equal("prod-suffix"))

			for _, badExpr := range []string{"${unclosed", "${}", "${:fallback}", "${[a.b}", `${[a\]}`, `${[a\}`, "${app.broken}"} {
				_, err = tc.ResolveTagValue(badExpr)
				Expect(err).To(HaveOccurred(), "expected error for %q", badExpr)
			}
		})

		It("exercises service registry adapters and fallback English validator when services are absent", func() {
			prev := services.Get()
			DeferCleanup(func() {
				services.Register(prev)
			})

			// 1. No services registered: nil config provider adapter & fallback English validator.
			services.Reset()
			tc := NewTypeCache()

			_, err := tc.ResolveTagValue("${app.missing}")
			Expect(err).To(HaveOccurred())

			type subHost struct {
				Fn func() `@:"Cache${app.missing}"`
			}
			fSub, _ := reflect.TypeFor[subHost]().FieldByName("Fn")
			present, err := tc.BindMember(&fSub, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())

			// Fallback validator: valid struct, tag-name precedence (config > private > json > lowerCamelCase),
			// duplicate leaf field names across nested structs, duplicate translated keys on the same struct,
			// required nested struct, and non-ValidationErrors error.
			type nestedLeaf struct {
				Name string `validate:"required"`
			}
			type fallbackSpec struct {
				A        string `config:"cfgKey" validate:"required"`
				B        string `private:"privKey" validate:"required"`
				C        string `json:"json_key" validate:"required"`
				DupOne   string `config:"dupKey" validate:"required"`
				DupTwo   string `config:"dupKey" validate:"required"`
				First    nestedLeaf
				Second   nestedLeaf
				ReqInner nestedLeaf `validate:"required"`
				MaxItems int        `validate:"gte=1"`
			}
			type emptyAnnoHost struct {
				Fn func() `@:"Cache"`
			}
			fEmpty, _ := reflect.TypeFor[emptyAnnoHost]().FieldByName("Fn")
			present, err = tc.BindMember(&fEmpty, "Cache", &fallbackSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(ContainSubstring("cfgKey"))
			Expect(err.Message()).To(ContainSubstring("privKey"))
			Expect(err.Message()).To(ContainSubstring("json_key"))
			Expect(err.Message()).To(ContainSubstring("maxItems"))
			Expect(err.Message()).To(ContainSubstring("dupKey"))
			Expect(err.Message()).To(ContainSubstring("reqInner"))

			present, err = tc.BindMember(&fEmpty, "Cache", &fallbackSpec{
				A:        "a",
				B:        "b",
				C:        "c",
				DupOne:   "d1",
				DupTwo:   "d2",
				First:    nestedLeaf{Name: "n1"},
				Second:   nestedLeaf{Name: "n2"},
				ReqInner: nestedLeaf{Name: "n3"},
				MaxItems: 1,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())

			nonStructErr := FallbackEnglishValidatorForTest().ValidateStruct(123)
			Expect(nonStructErr).To(HaveOccurred())
			Expect(nonStructErr.Name()).To(Equal("WrappedError"))

			// 2. Service adapters wrapping lang.Error, plain Go error, ErrConfigNotFound, and success.
			services.Register(&services.Registry{
				Config: &stubServiceConfigProvider{
					getFn: func(path string) (string, error) {
						switch path {
						case "ok":
							return "val", nil
						case "missing":
							return "", services.ErrConfigNotFound
						case "langerr":
							return "", NewError("CustomLangErr", "lang fail")
						default:
							return "", errors.New("std fail")
						}
					},
					unmarshalFn: func(path string, dst any) error {
						switch path {
						case "ok":
							dst.(*CacheMethodSpec).AliasKey = "loaded"
							return nil
						case "langerr":
							return NewError("CustomSubErr", "sub lang fail")
						default:
							return errors.New("sub std fail")
						}
					},
				},
				Validator: &stubServiceStructValidator{
					validateFn: func(dst any) error {
						switch dst.(*CacheMethodSpec).AliasKey {
						case "langerr":
							return NewError("CustomValErr", "val lang fail")
						case "stderr":
							return errors.New("val std fail")
						default:
							return nil
						}
					},
				},
			})

			val, err := tc.ResolveTagValue("${ok}")
			Expect(err).NotTo(HaveOccurred())
			Expect(val).To(Equal("val"))

			val, err = tc.ResolveTagValue("${missing:def}")
			Expect(err).NotTo(HaveOccurred())
			Expect(val).To(Equal("def"))

			_, err = tc.ResolveTagValue("${langerr}")
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("CustomLangErr"))

			_, err = tc.ResolveTagValue("${stderr}")
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("WrappedError"))

			type svcSubHost struct {
				OK      func() `@:"Cache${ok}"`
				LangErr func() `@:"Cache${langerr}"`
				StdErr  func() `@:"Cache${stderr}"`
				ValLang func() `@:"Cache{AliasKey=langerr}"`
				ValStd  func() `@:"Cache{AliasKey=stderr}"`
			}
			srt := reflect.TypeFor[svcSubHost]()

			fSOK, _ := srt.FieldByName("OK")
			var specOK CacheMethodSpec
			present, err = tc.BindMember(&fSOK, "Cache", &specOK)
			Expect(err).NotTo(HaveOccurred())
			Expect(present).To(BeTrue())
			Expect(specOK.AliasKey).To(Equal("loaded"))

			fSLang, _ := srt.FieldByName("LangErr")
			_, err = tc.BindMember(&fSLang, "Cache", &CacheMethodSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("CustomSubErr"))

			fSStd, _ := srt.FieldByName("StdErr")
			_, err = tc.BindMember(&fSStd, "Cache", &CacheMethodSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("WrappedError"))

			fVLang, _ := srt.FieldByName("ValLang")
			_, err = tc.BindMember(&fVLang, "Cache", &CacheMethodSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("CustomValErr"))

			fVStd, _ := srt.FieldByName("ValStd")
			_, err = tc.BindMember(&fVStd, "Cache", &CacheMethodSpec{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(Equal("val std fail"))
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

		It("omits resolved config values and value-bearing causes from conversion error diagnostics", func() {
			prev := services.Get()
			DeferCleanup(func() {
				services.Register(prev)
			})
			services.Reset()
			var logBuf bytes.Buffer
			services.Get().Logger.SetOutput(&logBuf)

			const secret = "super-secret-token-value"
			provider := &mapTagConfigProvider{
				values: map[string]string{
					"app.secret.timeout": secret,
				},
			}
			tc := NewTypeCache(WithTagConfigProvider(provider))

			// ParseField path (used by conditions and legacy annotations).
			type parseHost struct {
				sampleMultiAnnotation `Timeout:"${app.secret.timeout}"`
			}
			_, err := tc.Parse[sampleMultiAnnotation](reflect.TypeFor[*parseHost]())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
			err.LogError()
			Expect(logBuf.String()).To(ContainSubstring("${app.secret.timeout}"))
			Expect(logBuf.String()).NotTo(ContainSubstring(secret))

			// BindMember path.
			logBuf.Reset()
			type bindHost struct {
				Fn func() `@:"Cache{TTL=${app.secret.timeout}}"`
			}
			f, _ := reflect.TypeFor[bindHost]().FieldByName("Fn")
			present, err := tc.BindMember(&f, "Cache", &CacheMethodSpec{})
			Expect(present).To(BeTrue())
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("AnnotationTagError"))
			err.LogError()
			Expect(logBuf.String()).To(ContainSubstring("${app.secret.timeout}"))
			Expect(logBuf.String()).NotTo(ContainSubstring(secret))

			// Custom TagValueResolver without `${...}` syntax is also redacted.
			logBuf.Reset()
			tcResolver := NewTypeCache(WithTagValueResolver(func(string) (string, Error) {
				return secret, nil
			}))
			type resolverHost struct {
				sampleMultiAnnotation `Timeout:"opaque-ref"`
			}
			_, err = tcResolver.Parse[sampleMultiAnnotation](reflect.TypeFor[*resolverHost]())
			Expect(err).To(HaveOccurred())
			err.LogError()
			Expect(logBuf.String()).To(ContainSubstring("opaque-ref"))
			Expect(logBuf.String()).NotTo(ContainSubstring(secret))
		})
	})
})
