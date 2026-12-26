package config_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/config"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type cacheCloneModes struct {
	AUTO, DEEP, NONE Enum[cacheCloneModes]
}

type cacheCloneMode = Enum[cacheCloneModes]

type exportedNestedSpec struct {
	MaxEntries int           `validate:"gte=0"`
	GraceTTL   time.Duration `config:"grace_ttl"`
}

type exportedCacheSpec struct {
	Labels    map[string]string
	NestedPtr *exportedNestedSpec
	Name      string `validate:"required"`
	L2        string `private:"l2Backend"`
	Tags      []string
	Nested    exportedNestedSpec
	TTL       time.Duration `validate:"gt=0"`
	CloneMode cacheCloneMode
	L1Only    bool
	TxAware   bool
}

var _ = Describe("Exported Unmarshal, LookupConfigValue, and ValidateExported", func() {
	It("looks up scalar config values quietly with overrides and reports missing keys", func() {
		c := config.NewConfigFor(map[string]any{
			"app": map[string]any{
				"cache": map[string]any{
					"name": "users",
					"ttl":  "5m",
				},
			},
		})
		Expect(c.AddOverride("app.cache.ttl", "10m")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		v, err := c.LookupConfigValue("app.cache.name")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("users"))

		v, err = c.LookupConfigValue("app.cache.ttl")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("10m"))

		_, err = c.LookupConfigValue("app.cache.missing")
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("KeyNotFoundError"))

		_, err = c.LookupConfigValue("app..invalid")
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InvalidPathError"))
	})

	It("unmarshals exported structs using config tag, private tag, and acronym-aware lowerCamelCase without validating", func() {
		c := config.NewConfigFor(map[string]any{
			"cache": map[string]any{
				"users": map[string]any{
					"ttl":       "5m",
					"l2Backend": "redis:primary",
					"l1Only":    true,
					"txAware":   true,
					"cloneMode": "AUTO",
					"tags":      []any{"hot", "users"},
					"labels":    map[string]any{"tier": "gold"},
					"nested": map[string]any{
						"maxEntries": 100,
						"grace_ttl":  "30s",
					},
					"nestedPtr": map[string]any{
						"maxEntries": 50,
						"grace_ttl":  "15s",
					},
				},
			},
		})
		Expect(c.AddOverride("cache.users.ttl", "2m")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		sub, err := c.GetMapSubConfig("cache.users")
		Expect(err).NotTo(HaveOccurred())

		// Name is intentionally absent from YAML even though it has validate:"required"
		// because UnmarshalExported leaves validation for after inline tag overrides.
		spec := &exportedCacheSpec{}
		Expect(sub.UnmarshalExported(spec)).NotTo(HaveOccurred())

		Expect(spec.Name).To(BeEmpty())
		Expect(spec.TTL).To(Equal(2 * time.Minute))
		Expect(spec.L2).To(Equal("redis:primary"))
		Expect(spec.L1Only).To(BeTrue())
		Expect(spec.TxAware).To(BeTrue())
		Expect(spec.CloneMode).To(Equal(cacheCloneMode{}.New().AUTO))
		Expect(spec.Tags).To(Equal([]string{"hot", "users"}))
		Expect(spec.Labels).To(Equal(map[string]string{"tier": "gold"}))
		Expect(spec.Nested.MaxEntries).To(Equal(100))
		Expect(spec.Nested.GraceTTL).To(Equal(30 * time.Second))
		Expect(spec.NestedPtr).NotTo(BeNil())
		Expect(spec.NestedPtr.MaxEntries).To(Equal(50))
		Expect(spec.NestedPtr.GraceTTL).To(Equal(15 * time.Second))
	})

	It("skips unexported fields at every recursion depth in UnmarshalExported and preserves non-nil nested pointer state", func() {
		type nestedWithPrivate struct {
			Visible string
			Default string
			secret  string
			Count   int
		}
		type rootWithPrivate struct {
			NestedPtr *nestedWithPrivate
			Visible   string
			secret    string
			Nested    nestedWithPrivate
		}

		c := config.NewConfigFor(map[string]any{
			"visible": "root-ok",
			"secret":  "should-not-bind",
			"nested": map[string]any{
				"visible": "nested-ok",
				"secret":  "should-not-bind-nested",
			},
			"nestedPtr": map[string]any{
				"visible": "ptr-ok",
				"secret":  "should-not-bind-ptr",
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		origPtr := &nestedWithPrivate{Default: "keep-default", secret: "keep-ptr-secret"}
		target := &rootWithPrivate{
			secret:    "keep-root",
			Nested:    nestedWithPrivate{secret: "keep-nested"},
			NestedPtr: origPtr,
		}
		Expect(c.UnmarshalExported(target)).NotTo(HaveOccurred())
		Expect(target.Visible).To(Equal("root-ok"))
		Expect(target.secret).To(Equal("keep-root"))
		Expect(target.Nested.Visible).To(Equal("nested-ok"))
		Expect(target.Nested.secret).To(Equal("keep-nested"))
		Expect(target.NestedPtr).NotTo(BeNil())
		Expect(target.NestedPtr.Visible).To(Equal("ptr-ok"))
		Expect(target.NestedPtr.Default).To(Equal("keep-default"))
		Expect(target.NestedPtr.secret).To(Equal("keep-ptr-secret"))

		// Decode error inside nested pointer leaves caller's pointer untouched.
		cBad := config.NewConfigFor(map[string]any{
			"nestedPtr": map[string]any{
				"count": "not-an-int",
			},
		})
		Expect(cBad.InitConfig()).NotTo(HaveOccurred())
		existing := &nestedWithPrivate{Visible: "before", secret: "keep"}
		badTarget := &rootWithPrivate{NestedPtr: existing}
		Expect(cBad.UnmarshalExported(badTarget)).To(HaveOccurred())
		Expect(badTarget.NestedPtr).To(BeIdenticalTo(existing))
		Expect(badTarget.NestedPtr.Visible).To(Equal("before"))
		Expect(badTarget.NestedPtr.secret).To(Equal("keep"))
	})

	It("rejects invalid targets for UnmarshalExported", func() {
		c := config.NewConfigFor(map[string]any{"name": "x"})
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.UnmarshalExported(nil)).To(HaveOccurred())
		Expect(c.UnmarshalExported(exportedCacheSpec{})).To(HaveOccurred())
		var nilPtr *exportedCacheSpec
		Expect(c.UnmarshalExported(nilPtr)).To(HaveOccurred())
	})

	It("validates exported structs (pointer and value, including mixed fields and required nested structs) via ValidateExported", func() {
		c := config.NewConfig()
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		type requiredNested struct {
			Host string
		}
		type validatedSpec struct {
			Name       string `config:"cacheName" private:"legacyName" validate:"required"`
			LegacyOnly string `private:"legacyOnly" validate:"required"`
			secret     string
			Nested     requiredNested `validate:"required"`
			GraceTTL   time.Duration  `config:"grace_ttl" validate:"gt=0"`
			MaxEntries int            `validate:"gte=1"`
		}

		err := c.ValidateExported(&validatedSpec{secret: "ignored"})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
		valErr, ok := err.(*config.ValidationError)
		Expect(ok).To(BeTrue())
		Expect(valErr.Translations()).To(HaveKey("cacheName"))
		Expect(valErr.Translations()).NotTo(HaveKey("legacyName"))
		Expect(valErr.Translations()).To(HaveKey("legacyOnly"))
		Expect(valErr.Translations()).To(HaveKey("grace_ttl"))
		Expect(valErr.Translations()).To(HaveKey("maxEntries"))
		Expect(valErr.Translations()).To(HaveKey("nested"))

		// Struct value input is automatically wrapped in a pointer copy.
		err = c.ValidateExported(validatedSpec{secret: "ignored"})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))

		valid := validatedSpec{
			Name:       "users",
			LegacyOnly: "ok",
			secret:     "ignored",
			Nested:     requiredNested{Host: "redis"},
			GraceTTL:   time.Second,
			MaxEntries: 10,
		}
		Expect(c.ValidateExported(&valid)).NotTo(HaveOccurred())
		Expect(c.ValidateExported(valid)).NotTo(HaveOccurred())

		// Non-struct / nil inputs return a wrapped non-ValidationErrors Error.
		nonStructErr := c.ValidateExported(nil)
		Expect(nonStructErr).To(HaveOccurred())
		Expect(nonStructErr.Name()).To(Equal("WrappedError"))
		Expect(c.ValidateExported(123)).To(HaveOccurred())
	})
})
