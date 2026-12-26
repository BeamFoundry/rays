package container_test

import (
	"reflect"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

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
	for i := range st.NumField() {
		f := st.Field(i)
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

type PlaceholderInjectConsumer struct {
	Service
	selected *PlaceholderStorage `@:"Inject,Qualifier{${app.storage.selected}}"`
}

type LiteralQualifierConsumer struct {
	Service
	keyed *PlaceholderStorage `@:"Inject,Qualifier{tenant=${app.color:blue}}"`
	comma *PlaceholderStorage `@:"Inject,Qualifier{east,blue}"`
}

type MalformedInjectConsumer struct {
	Service
	broken *PlaceholderStorage `@:"Inject,Qualifier{unclosed"` //nolint:unused // Intentionally malformed to verify validateBeam rejection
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
	})

	It("rejects malformed @ tags during beam validation instead of silently skipping injection", func() {
		_, err := GetContainer().AddBeamFor(&MalformedInjectConsumer{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))
	})
})
