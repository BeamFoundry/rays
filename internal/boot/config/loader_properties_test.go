package config_test

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"testing/fstest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/lang"
	"github.com/BeamFoundry/rays/pkg/util"
)

// Custom test-only ConfigurationParsers and KeyValueConfigurationParser using unique extensions
// so they never interfere with YAML/JSON/Properties tests while verifying deterministic ordering.
var (
	customTreeARegexp = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*(?:-(.+))?\.customa$`)
	customTreeBRegexp = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*(?:-(.+))?\.customb$`)
	customKVRegexp    = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*(?:-(.+))?\.customkv$`)
)

type CustomTreeParserA struct{}

var _, _ = any(&CustomTreeParserA{}).(core.ConfigurationParser)

func (this *CustomTreeParserA) ParseConfigurationFilesystem(fsys fs.FS, loader func(m map[string]any, profile string)) lang.Error {
	return parseSimpleCustomTree(fsys, customTreeARegexp, loader)
}

type CustomTreeParserB struct{}

var _, _ = any(&CustomTreeParserB{}).(core.ConfigurationParser)

func (this *CustomTreeParserB) ParseConfigurationFilesystem(fsys fs.FS, loader func(m map[string]any, profile string)) lang.Error {
	return parseSimpleCustomTree(fsys, customTreeBRegexp, loader)
}

func parseSimpleCustomTree(fsys fs.FS, pattern *regexp.Regexp, loader func(m map[string]any, profile string)) lang.Error {
	err := fs.WalkDir(fsys, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		m := pattern.FindStringSubmatch(entry.Name())
		if len(m) == 0 {
			return nil
		}
		data, readErr := fs.ReadFile(fsys, path)
		if readErr != nil {
			return fmt.Errorf("read %s: %w", path, readErr)
		}
		k, v, ok := strings.Cut(strings.TrimSpace(string(data)), "=")
		if !ok {
			return fmt.Errorf("invalid custom file %s", path)
		}
		loader(map[string]any{"custom": map[string]any{k: v}}, m[1])
		return nil
	})
	if err != nil {
		return lang.NewErrorFrom(err)
	}
	return nil
}

type CustomKVParser struct{}

var _, _ = any(&CustomKVParser{}).(core.KeyValueConfigurationParser)

func (this *CustomKVParser) ParseKeyValueFilesystem(fsys fs.FS, loader func(entries []core.KeyValueEntry[string, string], profile string) lang.Error) lang.Error {
	err := fs.WalkDir(fsys, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		m := customKVRegexp.FindStringSubmatch(entry.Name())
		if len(m) == 0 {
			return nil
		}
		data, readErr := fs.ReadFile(fsys, path)
		if readErr != nil {
			return fmt.Errorf("read %s: %w", path, readErr)
		}
		k, v, ok := strings.Cut(strings.TrimSpace(string(data)), "=")
		if !ok {
			return fmt.Errorf("invalid customkv file %s", path)
		}
		return loader([]core.KeyValueEntry[string, string]{util.NewMapEntry(k, v)}, m[1])
	})
	if err != nil {
		return lang.NewErrorFrom(err)
	}
	return nil
}

var _ = Describe("PropertiesConfigFSLoader and Layer Precedence", func() {
	It("parses full Java .properties syntax including comments, separators, continuations, escapes, BOM, and verbatim placeholders", func() {
		raw := "\xEF\xBB\xBF" +
			"# hash comment\r\n" +
			"   ! bang comment\r" +
			"\n" +
			"   \t\f  \n" +
			"app.eq = equals value\r\n" +
			"app.colon: colon value\n" +
			"app.space   space separated value\n" +
			"app.empty=\n" +
			"app.bare\n" +
			"app.cont = hello \\\n" +
			"   \t world \\\r\n" +
			"   !\n" +
			"app.trailingSlash = path\\\\\n" +
			"app.escapes = tab\\tnew\\nret\\rform\\fslash\\\\eq\\=col\\:sp\\ hash\\#bang\\!unicode\\u0041\\u00e9\\é\n" +
			"app.placeholder = ${other.key:fallback}\n" +
			"server\\.port.host = 127.0.0.1\n" +
			"server\\.list[0].name = alpha\n" +
			"[bracket.key].value = ok\n" +
			"[key:with=special spaces] = special\n" +
			"app.eofCont = tail\\"

		fsys := fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: []byte(raw)},
		}

		var got []core.KeyValueEntry[string, string]
		loader := &config.PropertiesConfigFSLoader{}
		Expect(loader.ParseKeyValueFilesystem(fsys, func(entries []core.KeyValueEntry[string, string], profile string) lang.Error {
			Expect(profile).To(BeEmpty())
			got = entries
			return nil
		})).NotTo(HaveOccurred())

		kv := map[string]string{}
		for _, e := range got {
			kv[e.Key()] = e.Value()
		}
		Expect(kv).To(Equal(map[string]string{
			"app.eq":                    "equals value",
			"app.colon":                 "colon value",
			"app.space":                 "space separated value",
			"app.empty":                 "",
			"app.bare":                  "",
			"app.cont":                  "hello world !",
			"app.trailingSlash":         `path\`,
			"app.escapes":               "tab\tnew\nret\rform\fslash\\eq=col:sp hash#bang!unicodeAéé",
			"app.placeholder":           "${other.key:fallback}",
			"[server.port].host":        "127.0.0.1",
			"[server.list][0].name":     "alpha",
			"[bracket.key].value":       "ok",
			"[key:with=special spaces]": "special",
			"app.eofCont":               "tail",
		}))
	})

	It("returns parse errors on invalid unicode escapes in keys or values and on unreadable/failing FS", func() {
		badCases := map[string]string{
			"shortUnicodeInValue": "a = \\u123",
			"badHexInValue":       "a = \\uZZZZ",
			"shortUnicodeInKey":   "a\\u12 = 1",
			"badHexInKey":         "a\\uGHIJ = 1",
		}
		loader := &config.PropertiesConfigFSLoader{}
		for name, body := range badCases {
			fsys := fstest.MapFS{
				"app.properties": &fstest.MapFile{Data: []byte(body)},
			}
			Expect(loader.ParseKeyValueFilesystem(fsys, func(_ []core.KeyValueEntry[string, string], _ string) lang.Error {
				return nil
			})).To(HaveOccurred(), name)

			c := config.NewConfig()
			Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.InitConfig()).To(HaveOccurred(), name)
		}

		Expect(loader.ParseKeyValueFilesystem(failingFS{}, func(_ []core.KeyValueEntry[string, string], _ string) lang.Error {
			return nil
		})).To(HaveOccurred())
	})

	It("supports standalone .properties configuration including nested structs, maps, indexed slices, nested slices, and CSV scalar slices", func() {
		type AppConfig struct {
			ports   map[int]string
			name    string
			brokers []string
			nums    []int
			empty   []string
			books   []Book
			port    int
			timeout time.Duration
		}

		fsys := fstest.MapFS{
			"app.properties": &fstest.MapFile{
				Data: []byte(strings.Join([]string{
					"app.name = standalone",
					"app.port = 8080",
					"app.timeout = 5s",
					"app.brokers = host1:9092, host2:9092 , host3:9092",
					"app.nums = 10, 20, 30",
					"app.empty =   ",
					"app.ports.80 = http",
					"app.ports.443 = https",
					"app.books[0].title = Les Miserables",
					"app.books[0].author = Victor Hugo",
					"app.books[0].pages = 1232",
					"app.books[0].released = true",
					"app.books[1].title = Germinal",
					"app.books[1].author = Emile Zola",
					"app.books[1].pages = 592",
					"app.books[1].released = false",
					"matrix[0][1] = cell01",
					"matrix[1][0] = cell10",
					"server\\.port.host = 127.0.0.1",
				}, "\n")),
			},
		}

		c := config.NewConfig()
		Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		sub, err := c.GetMapSubConfig("app")
		Expect(err).NotTo(HaveOccurred())

		cfg := &AppConfig{}
		Expect(sub.Unmarshal(cfg)).NotTo(HaveOccurred())
		Expect(cfg.name).To(Equal("standalone"))
		Expect(cfg.port).To(Equal(8080))
		Expect(cfg.timeout).To(Equal(5 * time.Second))
		Expect(cfg.brokers).To(Equal([]string{"host1:9092", "host2:9092", "host3:9092"}))
		Expect(cfg.nums).To(Equal([]int{10, 20, 30}))
		Expect(cfg.empty).To(BeEmpty())
		Expect(cfg.empty).NotTo(BeNil())
		Expect(cfg.ports).To(Equal(map[int]string{80: "http", 443: "https"}))
		Expect(cfg.books).To(HaveLen(2))
		Expect(*cfg.books[0].title).To(Equal("Les Miserables"))
		Expect(cfg.books[0].pages).To(Equal(1232))
		Expect(*cfg.books[1].title).To(Equal("Germinal"))
		Expect(cfg.books[1].released).To(BeFalse())

		// Attached [N] lookup works uniformly in GetConfigValue and GetSubConfig
		Expect(c.GetConfigValue("app.books[1].author")).To(Equal("Emile Zola"))
		Expect(c.GetConfigValue("matrix[0][1]")).To(Equal("cell01"))
		Expect(c.GetConfigValue("matrix[1][0]")).To(Equal("cell10"))
		Expect(c.GetConfigValue("[server.port].host")).To(Equal("127.0.0.1"))
	})

	It("supports CSV whole-slice overrides and reports conversion errors on invalid CSV scalar slices", func() {
		type SliceCfg struct {
			brokers []string
			nums    []int
		}

		c := config.NewConfigFor(map[string]any{
			"app": map[string]any{
				"brokers": []any{"old1", "old2"},
				"nums":    "1, bad, 3",
			},
		})
		Expect(c.AddOverride("app.brokers", "new1, new2")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		sub, err := c.GetMapSubConfig("app")
		Expect(err).NotTo(HaveOccurred())

		// Bad int in CSV fails conversion
		bad := &SliceCfg{}
		Expect(sub.Unmarshal(bad)).To(HaveOccurred())

		// Fix nums via whole-slice override
		c2 := config.NewConfigFor(map[string]any{
			"app": map[string]any{
				"brokers": []any{"old1", "old2"},
				"nums":    []any{1},
			},
		})
		Expect(c2.AddOverride("app.brokers", "new1, new2")).NotTo(HaveOccurred())
		Expect(c2.AddOverride("app.nums", "7, 8")).NotTo(HaveOccurred())
		Expect(c2.InitConfig()).NotTo(HaveOccurred())

		sub2, err := c2.GetMapSubConfig("app")
		Expect(err).NotTo(HaveOccurred())
		good := &SliceCfg{}
		Expect(sub2.Unmarshal(good)).NotTo(HaveOccurred())
		Expect(good.brokers).To(Equal([]string{"new1", "new2"}))
		Expect(good.nums).To(Equal([]int{7, 8}))
	})

	It("replaces existing YAML/JSON keys case-insensitively and extends slices deterministically", func() {
		fsys := fstest.MapFS{
			"app.yaml": &fstest.MapFile{
				Data: []byte(strings.Join([]string{
					"server:",
					"  Port: 8080",
					"  Host: yaml-host",
					"  nullable:",
					"ambiguous:",
					"  Key: upper",
					"  key: lower",
					"favorites:",
					"  books:",
					"    - title: First",
					"    - title: Second",
					"  tags:",
					"    - a",
					"    - b",
				}, "\n")),
			},
			"app.properties": &fstest.MapFile{
				Data: []byte(strings.Join([]string{
					"server.port = 9090",
					"server.nullable.child = created-over-nil",
					"ambiguous.KEY = replaced-deterministic",
					"favorites.books.1.title = ReplacedSecond",
					"favorites.books[2].title = AppendedThird",
					"favorites.tags[1] = b-replaced",
					"favorites.tags[2] = c-appended",
				}, "\n")),
			},
		}

		c := config.NewConfig()
		Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		// Original key casing "Port" was replaced in place (no duplicate "port" sibling)
		Expect(c.GetConfigValue("server.Port")).To(Equal("9090"))
		_, dupErr := c.GetConfigValue("server.port")
		Expect(dupErr).To(HaveOccurred())

		Expect(c.GetConfigValue("server.Host")).To(Equal("yaml-host"))
		Expect(c.GetConfigValue("server.nullable.child")).To(Equal("created-over-nil"))

		// Deterministic case-insensitive tie-break: "Key" < "key"
		Expect(c.GetConfigValue("ambiguous.Key")).To(Equal("replaced-deterministic"))
		Expect(c.GetConfigValue("ambiguous.key")).To(Equal("lower"))

		// Slice replacement and extension
		Expect(c.GetConfigValue("favorites.books[0].title")).To(Equal("First"))
		Expect(c.GetConfigValue("favorites.books[1].title")).To(Equal("ReplacedSecond"))
		Expect(c.GetConfigValue("favorites.books[2].title")).To(Equal("AppendedThird"))
		Expect(c.GetConfigValue("favorites.tags[0]")).To(Equal("a"))
		Expect(c.GetConfigValue("favorites.tags[1]")).To(Equal("b-replaced"))
		Expect(c.GetConfigValue("favorites.tags[2]")).To(Equal("c-appended"))
	})

	It("rejects invalid paths and structural conflicts in .properties files (base, default, and profile)", func() {
		conflictCases := map[string]fstest.MapFS{
			"invalidEmptyKey": {
				"app.properties": &fstest.MapFile{Data: []byte("=value\n")},
			},
			"invalidAttachedNonInt": {
				"app.properties": &fstest.MapFile{Data: []byte("books[foo]=x\n")},
			},
			"invalidAttachedEmpty": {
				"app.properties": &fstest.MapFile{Data: []byte("books[]=x\n")},
			},
			"invalidAttachedNested": {
				"app.properties": &fstest.MapFile{Data: []byte("books[a[0]]=x\n")},
			},
			"invalidAttachedTrailing": {
				"app.properties": &fstest.MapFile{Data: []byte("books[0]bar=x\n")},
			},
			"scalarThenMap": {
				"app.properties": &fstest.MapFile{Data: []byte("a=1\na.b=2\n")},
			},
			"mapThenScalar": {
				"app.properties": &fstest.MapFile{Data: []byte("a.b=2\na=1\n")},
			},
			"mapThenIndexBracket": {
				"app.properties": &fstest.MapFile{Data: []byte("a.foo=1\na[0]=2\n")},
			},
			"sliceThenMapKey": {
				"app.properties": &fstest.MapFile{Data: []byte("a[0]=1\na.foo=2\n")},
			},
			"sliceMapElemThenScalar": {
				"app.properties": &fstest.MapFile{Data: []byte("books[0].title=A\nbooks[0]=B\n")},
			},
			"sliceScalarElemThenMap": {
				"app.properties": &fstest.MapFile{Data: []byte("books[0]=B\nbooks[0].title=A\n")},
			},
		}

		for name, fsys := range conflictCases {
			c := config.NewConfig()
			Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.InitConfig()).To(HaveOccurred(), name)
		}

		// Conflict inside defaultConfigFS
		cDef := config.NewConfig()
		Expect(cDef.AddDefaultConfigFS(conflictCases["scalarThenMap"])).NotTo(HaveOccurred())
		Expect(cDef.InitConfig()).To(HaveOccurred())

		// Conflict inside profile .properties against base YAML
		cProf := config.NewConfig()
		Expect(cProf.AddConfigFS(fstest.MapFS{
			"app.yaml":           &fstest.MapFile{Data: []byte("a: scalar\n")},
			"app-dev.properties": &fstest.MapFile{Data: []byte("a.b = conflict\n")},
		})).NotTo(HaveOccurred())
		Expect(cProf.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		Expect(cProf.InitConfig()).To(HaveOccurred())
	})

	It("enforces deterministic format, multi-FS, profile, custom parser, and AddOverride precedence", func() {
		defaultFS := fstest.MapFS{
			"defaults.json": &fstest.MapFile{
				Data: []byte(`{"order":{"layer":"default-json","fromDefaultJson":"yes"},"rays":{"profiles":{"active":"ignored"}}}`),
			},
			"defaults.yaml": &fstest.MapFile{
				Data: []byte("order:\n  layer: default-yaml\n"),
			},
			"defaults.properties": &fstest.MapFile{
				Data: []byte("order.layer = default-props\nrays.profiles.active = ignored-props\n"),
			},
			"defaults-dev.properties": &fstest.MapFile{
				Data: []byte("order.defaultProfile = should-not-load\n"),
			},
		}

		fs1 := fstest.MapFS{
			"app.json": &fstest.MapFile{
				Data: []byte(`{"order":{"sameFS":"json","fs1Only":"json"},"custom":{"val":"json"}}`),
			},
			"app.yaml": &fstest.MapFile{
				Data: []byte("order:\n  sameFS: yaml\n  yamlBeatsJson: yaml\ncustom:\n  val: yaml\n"),
			},
			"app.customa": &fstest.MapFile{
				Data: []byte("val=customA\n"),
			},
			"app.customb": &fstest.MapFile{
				Data: []byte("val=customB\n"),
			},
			"app.properties": &fstest.MapFile{
				Data: []byte("order.sameFS = props\norder.fs1VsFs2 = fs1-props\nrays.profiles.active = dev\ncustom.val = props\ncustom.kvOrder = props\n"),
			},
			"app.customkv": &fstest.MapFile{
				Data: []byte("custom.kvOrder=customKV\n"),
			},
			"app-dev.json": &fstest.MapFile{
				Data: []byte(`{"order":{"profileOrder":"dev-json"}}`),
			},
			"app-dev.yaml": &fstest.MapFile{
				Data: []byte("order:\n  profileOrder: dev-yaml\n  basePropsVsProfileYaml: dev-yaml\n"),
			},
			"app-dev.properties": &fstest.MapFile{
				Data: []byte("order.profileOrder = dev-props\nrays.profiles.active = prod\n"),
			},
		}

		// fs2 only has JSON; later AddConfigFS must beat fs1's Properties in the same layer!
		fs2 := fstest.MapFS{
			"app.json": &fstest.MapFile{
				Data: []byte(`{"order":{"fs1VsFs2":"fs2-json","overrideMe":"fs2-json"}}`),
			},
		}

		c := config.NewConfig()
		Expect(c.AddDefaultConfigFS(defaultFS)).NotTo(HaveOccurred())
		Expect(c.AddConfigFS(fs1)).NotTo(HaveOccurred())
		Expect(c.AddConfigFS(fs2)).NotTo(HaveOccurred())
		Expect(c.AddOverride("order.overrideMe", "cli-override")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		// Active profile resolved from base .properties (default & profile rays.profiles.active stripped)
		Expect(c.ActiveProfiles()).To(Equal([]string{"dev"}))

		// Default layer: Properties beat YAML & JSON, default profile file skipped
		Expect(c.GetConfigValue("order.layer")).To(Equal("default-props"))
		Expect(c.GetConfigValue("order.fromDefaultJson")).To(Equal("yes"))
		_, defProfErr := c.GetConfigValue("order.defaultProfile")
		Expect(defProfErr).To(HaveOccurred())

		// Same FS, same layer: JSON < YAML < CustomTreeA < CustomTreeB < Properties < CustomKV
		Expect(c.GetConfigValue("order.sameFS")).To(Equal("props"))
		Expect(c.GetConfigValue("order.yamlBeatsJson")).To(Equal("yaml"))
		Expect(c.GetConfigValue("custom.val")).To(Equal("props"))
		Expect(c.GetConfigValue("custom.kvOrder")).To(Equal("customKV"))

		// Later AddConfigFS beats earlier AddConfigFS regardless of format
		Expect(c.GetConfigValue("order.fs1VsFs2")).To(Equal("fs2-json"))

		// Profile beats base, and within profile JSON < YAML < Properties
		Expect(c.GetConfigValue("order.profileOrder")).To(Equal("dev-props"))
		Expect(c.GetConfigValue("order.basePropsVsProfileYaml")).To(Equal("dev-yaml"))

		// AddOverride always wins
		Expect(c.GetConfigValue("order.overrideMe")).To(Equal("cli-override"))

		// Clear() + re-InitConfig() is cleanly idempotent without mutating programmatic sources
		c.Clear()
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.ActiveProfiles()).To(Equal([]string{"dev"}))
		Expect(c.GetConfigValue("order.profileOrder")).To(Equal("dev-props"))
		Expect(c.GetConfigValue("order.fs1VsFs2")).To(Equal("fs2-json"))
	})

	It("supports attached [N] index brackets in AddOverride consistently with dotted and bracketed paths", func() {
		c := config.NewConfigFor(map[string]any{
			"favorites": map[string]any{
				"books": []any{
					map[string]any{"title": "A"},
					map[string]any{"title": "B"},
				},
			},
		})
		Expect(c.AddOverride("favorites.books[1].title", "OverrideB")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.GetConfigValue("favorites.books[1].title")).To(Equal("OverrideB"))
		Expect(c.GetConfigValue("favorites.books.1.title")).To(Equal("OverrideB"))
		Expect(c.GetConfigValue("favorites.books.[1].title")).To(Equal("OverrideB"))

		// Traversing through a scalar in GetSubConfig returns InvalidTypeKeyError
		_, scalarSubErr := c.GetSubConfig("favorites.books[1].title.nested")
		Expect(scalarSubErr).To(HaveOccurred())
		Expect(scalarSubErr.Name()).To(Equal("InvalidTypeKeyError"))
	})
})
