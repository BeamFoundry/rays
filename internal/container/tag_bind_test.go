package container_test

import (
	"reflect"
	"strings"
	"testing/fstest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/container"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
)

type repoCloneModes struct {
	AUTO, DEEP, NONE Enum[repoCloneModes]
}

type repoCloneMode = Enum[repoCloneModes]

type RepoCacheable interface {
	_RepoCacheable()
}

type RepoCacheableSpec struct {
	Name      string        `validate:"required"`
	L2        string        `config:"l2"`
	TTL       time.Duration `validate:"gt=0"`
	CloneMode repoCloneMode
	TxAware   bool
}

type RepoMethodCacheSpec struct {
	TTL      time.Duration `validate:"gte=0"`
	CacheNil bool
	L1Only   bool
}

type RepoEvictSpec struct {
	Key string `alias:"_"`
	All bool
}

// CacheRepositoryBase simulates an InnerBeamPostConstruct base embedded inside
// a user repository (like rays-cache's repository integration).
type CacheRepositoryBase struct {
	methodSpecs map[string]RepoMethodCacheSpec
	skipped     map[string]bool
	evicts      map[string][]RepoEvictSpec
	classSpec   RepoCacheableSpec
	hasClass    bool
}

var _ InnerBeamPostConstruct = &CacheRepositoryBase{}

func (b *CacheRepositoryBase) PostConstruct(parent any) Error {
	rt := reflect.TypeOf(parent)
	spec := RepoCacheableSpec{TTL: time.Minute}
	present, err := DefaultTypeCache.BindAnnotation[RepoCacheable](rt, &spec)
	if err != nil {
		return err
	}
	b.hasClass = present
	b.classSpec = spec

	b.methodSpecs = map[string]RepoMethodCacheSpec{}
	b.skipped = map[string]bool{}
	b.evicts = map[string][]RepoEvictSpec{}

	st := rt.Elem()
	for f := range st.Fields() {
		if skip, err := DefaultTypeCache.BindMember(&f, "CacheSkip", nil); err != nil {
			return err
		} else if skip {
			b.skipped[f.Name] = true
		}

		var mSpec RepoMethodCacheSpec
		if ok, err := DefaultTypeCache.BindMember(&f, "Cache", &mSpec); err != nil {
			return err
		} else if ok {
			b.methodSpecs[f.Name] = mSpec
		}

		var eSpecs []RepoEvictSpec
		if ok, err := DefaultTypeCache.BindMember(&f, "CacheEvict", &eSpecs); err != nil {
			return err
		} else if ok {
			b.evicts[f.Name] = eSpecs
		}
	}
	return nil
}

type CachedUserRepository struct {
	Repository
	RepoCacheable `@:"${app.cache.users}" L2:"${app.cache.l2:redis:fallback}"`

	findByEmail  func(string) Optional[*string] `@:"Cache${app.cache.methods.findByEmail}{CacheNil}"`        //nolint:unused // Inspected via reflection in PostConstruct
	findByRole   func(string) []*string         `@:"Cache{TTL=${app.cache.roleTtl:30s},L1Only}"`             //nolint:unused // Inspected via reflection in PostConstruct
	liveCount    func() int64                   `@:"CacheSkip"`                                              //nolint:unused // Inspected via reflection in PostConstruct
	evictByEmail func(string) Error             `@:"CacheEvict{Key=findByEmail},CacheEvict{Key=findByRole}"` //nolint:unused // Inspected via reflection in PostConstruct

	CacheRepositoryBase
}

type InvalidCachedRepository struct {
	Repository
	RepoCacheable `TTL:"5m"`
	CacheRepositoryBase
}

type PlaceholderStorage struct {
	Component
	id string
}

type PlaceholderStorageConfig struct {
	Configuration
}

func (c *PlaceholderStorageConfig) PrimaryStorage(
	_ struct {
		Qualifier `Name:"${app.storage.primary:aws}"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "primary-storage"}
}

func (c *PlaceholderStorageConfig) BackupStorage(
	_ struct {
		Qualifier `Name:"gcp"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "backup-storage"}
}

func (c *PlaceholderStorageConfig) KeyedQualifierStorage(
	_ struct {
		Qualifier `Name:"tenant=blue"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "tenant-blue-storage"}
}

func (c *PlaceholderStorageConfig) CommaQualifierStorage(
	_ struct {
		Qualifier `Name:"east,blue"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "east-blue-storage"}
}

func (c *PlaceholderStorageConfig) TrailingCommaQualifierStorage(
	_ struct {
		Qualifier `Name:"east,"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "trailing-comma-storage"}
}

func (c *PlaceholderStorageConfig) LeadingEqQualifierStorage(
	_ struct {
		Qualifier `Name:"=blue"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "leading-eq-storage"}
}

func (c *PlaceholderStorageConfig) NestedBraceQualifierStorage(
	_ struct {
		Qualifier `Name:"tenant{blue}"`
	},
) *PlaceholderStorage {
	return &PlaceholderStorage{id: "nested-brace-storage"}
}

type PlaceholderInjectConsumer struct {
	Service
	selected *PlaceholderStorage `@:"Inject,Qualifier{${app.storage.selected}}"`
}

type LiteralQualifierConsumer struct {
	Service
	keyed         *PlaceholderStorage `@:"Inject,Qualifier{tenant=${app.color:blue}}"`
	comma         *PlaceholderStorage `@:"Inject,Qualifier{east,blue}"`
	trailingComma *PlaceholderStorage `@:"Inject,Qualifier{east,}"`
	leadingEq     *PlaceholderStorage `@:"Inject,Qualifier{=blue}"`
	nestedBrace   *PlaceholderStorage `@:"Inject,Qualifier{tenant{blue}}"`
}

type MalformedInjectOptionsConsumer struct {
	Service
	broken map[string]*PlaceholderStorage `@:"Inject{GroupBy=Server,}"` //nolint:unused // Intentionally malformed to verify strict Inject option parsing
}

type BlankPlaceholderProfileBeam struct {
	Component
	ConditionalOnProfile `Name:"${app.feature.profiles}"`
}

type BlankPlaceholderPropNameBeam struct {
	Component
	ConditionalOnProperty `Name:"${app.feature.propName}"`
}

type BlankPlaceholderPropNameMatchMissingBeam struct {
	Component
	ConditionalOnProperty `Name:"${app.feature.propName}" MatchIfMissing:"true"`
}

type BlankPlaceholderHavingValueBeam struct {
	Component
	ConditionalOnProperty `Name:"app.feature.flag" HavingValue:"${app.feature.expected}"`
}

type MalformedInjectConsumer struct {
	Service
	broken *PlaceholderStorage `@:"Inject,Qualifier{unclosed"` //nolint:unused // Intentionally malformed to verify validateBeam rejection
}

type EmbeddedDep interface {
	Ping() string
}

type EmbeddedDepImpl struct {
	Component
	Primary
}

func (e *EmbeddedDepImpl) Ping() string {
	return "pong"
}

type EmbeddedDepConsumer struct {
	Service
	EmbeddedDep `@:"Inject"`
}

type EmbeddedStructMarkerKVRepo struct {
	Repository
	RepoCacheable `@:"Name=orders,TTL=3m"`
	CacheRepositoryBase
}

type MalformedEmbeddedMarkerUnclosed struct {
	Component
	RepoCacheable `@:"${unclosed"`
}

type MalformedEmbeddedInjectBrace struct {
	Component
	EmbeddedDep `@:"Inject{GroupBy=Server"`
}

type MalformedEmbeddedInjectComma struct {
	Component
	EmbeddedDep `@:"Inject,Qualifier{unclosed"`
}

type MissingOptionPlaceholderConsumer struct {
	Service
	items map[string]*PlaceholderStorage `@:"Inject{Flag,GroupBy=${missing.group}}"` //nolint:unused // Intentionally triggers missing placeholder error
}

type BareAttributeInjectConsumer struct {
	Service
	selected *PlaceholderStorage `@:"Inject{Flag},Primary,Qualifier{}"` //nolint:unused // Inspected via reflection in tag parsing test
}

var _ = Describe("Container Tag Binding & Placeholder Integration", func() {
	It("binds struct and member annotations from real BootLoader YAML config and overrides inside InnerBeamPostConstruct", func() {
		Expect(GetContainer().LoadConfig(map[string]any{
			"app": map[string]any{
				"cache": map[string]any{
					"users": map[string]any{
						"name":      "users",
						"ttl":       "5m",
						"l2":        "redis:initial",
						"txAware":   true,
						"cloneMode": "AUTO",
					},
					"methods": map[string]any{
						"findByEmail": map[string]any{
							"ttl": "2m",
						},
					},
				},
			},
		})).NotTo(HaveOccurred())
		Expect(GetContainer().AddOverride("app.cache.users.ttl", "7m")).NotTo(HaveOccurred())

		AddBeamFor(&CachedUserRepository{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

		repo := GetBeamDefaultInstance[*CachedUserRepository]()
		Expect(repo.hasClass).To(BeTrue())
		Expect(repo.classSpec.Name).To(Equal("users"))
		Expect(repo.classSpec.TTL).To(Equal(7 * time.Minute))
		Expect(repo.classSpec.L2).To(Equal("redis:fallback"))
		Expect(repo.classSpec.TxAware).To(BeTrue())
		Expect(repo.classSpec.CloneMode).To(Equal(repoCloneMode{}.New().AUTO))

		Expect(repo.methodSpecs["findByEmail"]).To(Equal(RepoMethodCacheSpec{
			TTL:      2 * time.Minute,
			CacheNil: true,
		}))
		Expect(repo.methodSpecs["findByRole"]).To(Equal(RepoMethodCacheSpec{
			TTL:    30 * time.Second,
			L1Only: true,
		}))
		Expect(repo.skipped["liveCount"]).To(BeTrue())
		Expect(repo.evicts["evictByEmail"]).To(Equal([]RepoEvictSpec{
			{Key: "findByEmail"},
			{Key: "findByRole"},
		}))
	})

	It("validates bound structs using BootLoader's configured localized MessageSourceValidator", func() {
		Expect(GetContainer().LoadConfig(map[string]any{
			"rays": map[string]any{
				"locale": "fr",
				"localization": map[string]any{
					"bundles": map[string]any{
						"fr": "fr",
					},
				},
			},
		})).NotTo(HaveOccurred())

		AddBeamFor(&InvalidCachedRepository{})
		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
		Expect(err.Message()).To(ContainSubstring("obligatoire"))
	})

	It("resolves ${...} placeholders in Qualifier BeamAttributes and @:Inject,Qualifier{${...}} tags", func() {
		Expect(GetContainer().LoadConfig(map[string]any{
			"app": map[string]any{
				"storage": map[string]any{
					"primary":  "s3",
					"selected": "s3",
				},
			},
		})).NotTo(HaveOccurred())

		AddBeamFor(&PlaceholderStorageConfig{})
		AddBeamFor(&PlaceholderInjectConsumer{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

		consumer := GetBeamDefaultInstance[*PlaceholderInjectConsumer]()
		Expect(consumer.selected).NotTo(BeNil())
		Expect(consumer.selected.id).To(Equal("primary-storage"))
	})

	It("fails initialization when an @:Inject qualifier placeholder references a missing config key", func() {
		AddBeamFor(&PlaceholderStorageConfig{})
		AddBeamFor(&PlaceholderInjectConsumer{})

		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("BeamInjectionError"))
	})

	It("preserves literal attribute payloads containing '=' or ',' alongside placeholder interpolation", func() {
		AddBeamFor(&PlaceholderStorageConfig{})
		AddBeamFor(&LiteralQualifierConsumer{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

		consumer := GetBeamDefaultInstance[*LiteralQualifierConsumer]()
		Expect(consumer.keyed).NotTo(BeNil())
		Expect(consumer.keyed.id).To(Equal("tenant-blue-storage"))
		Expect(consumer.comma).NotTo(BeNil())
		Expect(consumer.comma.id).To(Equal("east-blue-storage"))
		Expect(consumer.trailingComma).NotTo(BeNil())
		Expect(consumer.trailingComma.id).To(Equal("trailing-comma-storage"))
		Expect(consumer.leadingEq).NotTo(BeNil())
		Expect(consumer.leadingEq.id).To(Equal("leading-eq-storage"))
		Expect(consumer.nestedBrace).NotTo(BeNil())
		Expect(consumer.nestedBrace.id).To(Equal("nested-brace-storage"))
	})

	It("rejects malformed @ tags during beam validation instead of silently skipping injection", func() {
		_, err := GetContainer().AddBeamFor(&MalformedInjectConsumer{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))

		_, err = GetContainer().AddBeamFor(&MalformedInjectOptionsConsumer{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))

		_, err = GetContainer().AddBeamFor(&MalformedEmbeddedMarkerUnclosed{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))

		_, err = GetContainer().AddBeamFor(&MalformedEmbeddedInjectBrace{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))

		_, err = GetContainer().AddBeamFor(&MalformedEmbeddedInjectComma{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))
	})

	It("injects explicitly tagged embedded dependency interfaces while still skipping struct marker interfaces", func() {
		AddBeamFor(&EmbeddedDepImpl{})
		AddBeamFor(&EmbeddedDepConsumer{})
		AddBeamFor(&EmbeddedStructMarkerKVRepo{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

		consumer := GetBeamDefaultInstance[*EmbeddedDepConsumer]()
		Expect(consumer.EmbeddedDep).NotTo(BeNil())
		Expect(consumer.Ping()).To(Equal("pong"))

		repo := GetBeamDefaultInstance[*EmbeddedStructMarkerKVRepo]()
		Expect(repo.hasClass).To(BeTrue())
		Expect(repo.classSpec.Name).To(Equal("orders"))
		Expect(repo.classSpec.TTL).To(Equal(3 * time.Minute))
	})

	It("handles nil fields, bare Inject options, empty attribute bodies, and missing Inject option placeholders", func() {
		Expect(container.NewAnnotationField(nil)).To(BeNil())

		f, _ := reflect.TypeFor[BareAttributeInjectConsumer]().FieldByName("selected")
		af := container.NewAnnotationField(&f)
		Expect(af).NotTo(BeNil())
		Expect(af.Err()).NotTo(HaveOccurred())
		Expect(af.Inject()).To(BeTrue())
		Expect(af.Options()).To(BeEmpty())
		Expect(af.Attributes()).To(HaveKeyWithValue("Primary", ""))
		Expect(af.Attributes()).To(HaveKeyWithValue("Qualifier", ""))

		fMissing, _ := reflect.TypeFor[MissingOptionPlaceholderConsumer]().FieldByName("items")
		afMissing := container.NewAnnotationField(&fMissing)
		Expect(afMissing).NotTo(BeNil())
		Expect(afMissing.Err()).To(HaveOccurred())
		Expect(afMissing.Err().Name()).To(Equal("AnnotationTagError"))
	})

	It("treats ConditionalOnProfile expressions resolving to blank/whitespace as false rather than unconditional", func() {
		Expect(GetContainer().LoadConfig(map[string]any{
			"app": map[string]any{
				"feature": map[string]any{
					"profiles": "   ",
				},
			},
		})).NotTo(HaveOccurred())
		Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		AddBeamFor(&BlankPlaceholderProfileBeam{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(GetContainer().FindBeams(reflect.TypeFor[*BlankPlaceholderProfileBeam]())).To(BeEmpty())

		GetContainer().Reset()
		Expect(GetContainer().LoadConfig(map[string]any{
			"app": map[string]any{
				"feature": map[string]any{
					"profiles": "dev",
				},
			},
		})).NotTo(HaveOccurred())
		Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		AddBeamFor(&BlankPlaceholderProfileBeam{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(GetContainer().FindBeams(reflect.TypeFor[*BlankPlaceholderProfileBeam]())).To(HaveLen(1))
	})

	It("handles ConditionalOnProperty Name and HavingValue placeholders resolving to blank strings", func() {
		// Blank resolved Name falls back to MatchIfMissing (false by default, true if set).
		// Blank resolved HavingValue compares against "" rather than falling through to ParseBool.
		Expect(GetContainer().LoadConfig(map[string]any{
			"app": map[string]any{
				"feature": map[string]any{
					"propName": "   ",
					"flag":     "true",
					"expected": "",
				},
			},
		})).NotTo(HaveOccurred())
		AddBeamFor(&BlankPlaceholderPropNameBeam{})
		AddBeamFor(&BlankPlaceholderPropNameMatchMissingBeam{})
		AddBeamFor(&BlankPlaceholderHavingValueBeam{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(GetContainer().FindBeams(reflect.TypeFor[*BlankPlaceholderPropNameBeam]())).To(BeEmpty())
		Expect(GetContainer().FindBeams(reflect.TypeFor[*BlankPlaceholderPropNameMatchMissingBeam]())).To(HaveLen(1))
		Expect(GetContainer().FindBeams(reflect.TypeFor[*BlankPlaceholderHavingValueBeam]())).To(BeEmpty())

		// When flag is also "", explicit blank HavingValue matches.
		GetContainer().Reset()
		Expect(GetContainer().LoadConfig(map[string]any{
			"app": map[string]any{
				"feature": map[string]any{
					"flag":     "",
					"expected": "",
				},
			},
		})).NotTo(HaveOccurred())
		AddBeamFor(&BlankPlaceholderHavingValueBeam{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(GetContainer().FindBeams(reflect.TypeFor[*BlankPlaceholderHavingValueBeam]())).To(HaveLen(1))
	})

	It("resolves escaped bracketed keys from .properties files in @ tag placeholders and direct config objects", func() {
		fsys := fstest.MapFS{
			"app.properties": &fstest.MapFile{
				Data: []byte(strings.Join([]string{
					`a\[b\]\:c = from-props`,
					`a\\b = slash-val`,
					`a\[b\].cache.name = users`,
					`a\[b\].cache.ttl = 3m`,
				}, "\n")),
			},
		}
		Expect(GetContainer().AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

		type bracketedHost struct {
			RepoCacheable `@:"${[a\\[b\\]].cache}"`
			Evict         func() `@:"Evict{Key=${[a\\[b\\]:c]:fb}-${[a\\\\b]:fb}-${[missing\\]k:c]:def:val}}"`
		}

		var structSpec RepoCacheableSpec
		present, err := DefaultTypeCache.BindAnnotation[RepoCacheable](reflect.TypeFor[*bracketedHost](), &structSpec)
		Expect(err).NotTo(HaveOccurred())
		Expect(present).To(BeTrue())
		Expect(structSpec.Name).To(Equal("users"))
		Expect(structSpec.TTL).To(Equal(3 * time.Minute))

		f, _ := reflect.TypeFor[bracketedHost]().FieldByName("Evict")
		var evictSpec RepoEvictSpec
		present, err = DefaultTypeCache.BindMember(&f, "Evict", &evictSpec)
		Expect(err).NotTo(HaveOccurred())
		Expect(present).To(BeTrue())
		Expect(evictSpec.Key).To(Equal("from-props-slash-val-def:val"))
	})
})
