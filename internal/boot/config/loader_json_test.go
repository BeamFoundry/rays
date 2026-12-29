package config_test

import (
	"math"
	"testing/fstest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/config"
)

var _ = Describe("JsonConfigFSLoader", func() {
	It("parses valid JSON configuration filenames and skips invalid or trailing-suffix files", func() {
		fsys := fstest.MapFS{
			"a.json":              &fstest.MapFile{Data: []byte(`{"file":"a.json"}`)},
			"v1.json":             &fstest.MapFile{Data: []byte(`{"file":"v1.json"}`)},
			"app_2.json":          &fstest.MapFile{Data: []byte(`{"file":"app_2.json"}`)},
			"app-prod.json":       &fstest.MapFile{Data: []byte(`{"file":"app-prod.json"}`)},
			"app2-us-east-1.json": &fstest.MapFile{Data: []byte(`{"file":"app2-us-east-1.json"}`)},
			"app-v1.0.json":       &fstest.MapFile{Data: []byte(`{"file":"app-v1.0.json"}`)},
			"my-app.json":         &fstest.MapFile{Data: []byte(`{"file":"my-app.json"}`)},

			// Invalid filenames that must be skipped
			"app.json.bak":      &fstest.MapFile{Data: []byte(`{invalid`)},
			"app-prod.json.bak": &fstest.MapFile{Data: []byte(`{invalid`)},
			"app-.json":         &fstest.MapFile{Data: []byte(`{invalid`)},
			"App.json":          &fstest.MapFile{Data: []byte(`{invalid`)},
			"1app.json":         &fstest.MapFile{Data: []byte(`{invalid`)},
			"_app.json":         &fstest.MapFile{Data: []byte(`{invalid`)},
			".json":             &fstest.MapFile{Data: []byte(`{invalid`)},
			"app.JSON":          &fstest.MapFile{Data: []byte(`{invalid`)},
			"notread.txt":       &fstest.MapFile{Data: []byte(`{invalid`)},
		}

		loaded := map[string]string{}
		loader := &config.JsonConfigFSLoader{}
		err := loader.ParseConfigurationFilesystem(fsys, func(m map[string]any, profile string) {
			file, ok := m["file"].(string)
			Expect(ok).To(BeTrue())
			loaded[file] = profile
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded).To(Equal(map[string]string{
			"a.json":              "",
			"v1.json":             "",
			"app_2.json":          "",
			"app-prod.json":       "prod",
			"app2-us-east-1.json": "us-east-1",
			"app-v1.0.json":       "v1.0",
			"my-app.json":         "app",
		}))
	})

	It("preserves integer, uint64, float64, overflow-number, nested object, array, bool, and string fidelity", func() {
		fsys := fstest.MapFS{
			"app.json": &fstest.MapFile{
				Data: []byte(`{
					"server": {
						"host": "localhost",
						"port": 8080,
						"bigInt": 9223372036854775807,
						"bigUint": 18446744073709551615,
						"ratio": 1.25,
						"sci": 1e3,
						"huge": 1e400,
						"enabled": true,
						"empty": null,
						"tags": ["alpha", 42, {"nested": 7}]
					}
				}`),
			},
		}

		var parsed map[string]any
		loader := &config.JsonConfigFSLoader{}
		err := loader.ParseConfigurationFilesystem(fsys, func(m map[string]any, _ string) {
			parsed = m
		})
		Expect(err).NotTo(HaveOccurred())

		server := parsed["server"].(map[string]any)
		Expect(server["port"]).To(Equal(int64(8080)))
		Expect(server["bigInt"]).To(Equal(int64(math.MaxInt64)))
		Expect(server["bigUint"]).To(Equal(uint64(math.MaxUint64)))
		Expect(server["ratio"]).To(Equal(1.25))
		Expect(server["sci"]).To(Equal(1000.0))
		Expect(server["huge"]).To(Equal("1e400"))
		Expect(server["enabled"]).To(BeTrue())
		Expect(server["empty"]).To(BeNil())

		tags := server["tags"].([]any)
		Expect(tags).To(HaveLen(3))
		Expect(tags[0]).To(Equal("alpha"))
		Expect(tags[1]).To(Equal(int64(42)))
		Expect(tags[2].(map[string]any)["nested"]).To(Equal(int64(7)))

		// Verify full Config loading, GetConfigValue (exact large integer string, no 1e+06), and Unmarshal
		type ServerProps struct {
			host    string
			port    int
			bigInt  int64
			bigUint uint64
			ratio   float64
			enabled bool
		}
		c := config.NewConfig()
		Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		bigIntStr, lookupErr := c.GetConfigValue("server.bigInt")
		Expect(lookupErr).NotTo(HaveOccurred())
		Expect(bigIntStr).To(Equal("9223372036854775807"))

		sub, subErr := c.GetMapSubConfig("server")
		Expect(subErr).NotTo(HaveOccurred())
		props := &ServerProps{}
		Expect(sub.Unmarshal(props)).NotTo(HaveOccurred())
		Expect(props.host).To(Equal("localhost"))
		Expect(props.port).To(Equal(8080))
		Expect(props.bigInt).To(Equal(int64(math.MaxInt64)))
		Expect(props.bigUint).To(Equal(uint64(math.MaxUint64)))
		Expect(props.ratio).To(Equal(1.25))
		Expect(props.enabled).To(BeTrue())
	})

	It("rejects malformed JSON, non-object roots, trailing tokens, and read/walk errors", func() {
		invalidCases := map[string]string{
			"malformed": `{"a": }`,
			"empty":     ``,
			"array":     `[1, 2, 3]`,
			"string":    `"hello"`,
			"number":    `42`,
			"null":      `null`,
			"trailing":  `{"a": 1} {"b": 2}`,
		}

		loader := &config.JsonConfigFSLoader{}
		for name, body := range invalidCases {
			fsys := fstest.MapFS{
				"app.json": &fstest.MapFile{Data: []byte(body)},
			}
			Expect(loader.ParseConfigurationFilesystem(fsys, func(_ map[string]any, _ string) {})).To(HaveOccurred(), name)

			c := config.NewConfig()
			Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.InitConfig()).To(HaveOccurred(), name)
		}

		Expect(loader.ParseConfigurationFilesystem(failingFS{}, func(_ map[string]any, _ string) {})).To(HaveOccurred())

		unreadableJSON := unreadableFileFS{
			FS: fstest.MapFS{
				"app.json": &fstest.MapFile{Data: []byte(`{"a":1}`)},
			},
		}
		Expect(loader.ParseConfigurationFilesystem(unreadableJSON, func(_ map[string]any, _ string) {})).To(HaveOccurred())
	})

	It("activates profiles from rays.profiles.active in base JSON and strips it from default and profile JSON", func() {
		defaultFS := fstest.MapFS{
			"defaults.json": &fstest.MapFile{
				Data: []byte(`{"rays":{"profiles":{"active":"ignored-default"}},"app":{"name":"default"}}`),
			},
			"defaults-dev.json": &fstest.MapFile{
				Data: []byte(`{"app":{"name":"should-not-load-from-default-profile"}}`),
			},
		}
		appFS := fstest.MapFS{
			"app.json": &fstest.MapFile{
				Data: []byte(`{"rays":{"profiles":{"active":"dev"}},"app":{"env":"base"}}`),
			},
			"app-dev.json": &fstest.MapFile{
				Data: []byte(`{"rays":{"profiles":{"active":"prod"}},"app":{"env":"dev"}}`),
			},
			"app-prod.json": &fstest.MapFile{
				Data: []byte(`{"app":{"env":"prod"}}`),
			},
		}

		c := config.NewConfig()
		Expect(c.AddDefaultConfigFS(defaultFS)).NotTo(HaveOccurred())
		Expect(c.AddConfigFS(appFS)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.ActiveProfiles()).To(Equal([]string{"dev"}))
		env, err := c.GetConfigValue("app.env")
		Expect(err).NotTo(HaveOccurred())
		Expect(env).To(Equal("dev"))
		name, err := c.GetConfigValue("app.name")
		Expect(err).NotTo(HaveOccurred())
		Expect(name).To(Equal("default"))
	})
})
