package config_test

import (
	"bytes"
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

	It("supports zero-value Config facade calls safely while preserving component instances", func() {
		var zero config.Config
		Expect(zero.ActiveProfiles()).To(BeEmpty())

		v1 := config.GetConfigValidator(&zero)
		l1 := config.GetConfigLogger(&zero)

		Expect(zero.AddConfigFS(fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: []byte("app.name = zero-init\n")},
		})).NotTo(HaveOccurred())
		Expect(zero.InitConfig()).NotTo(HaveOccurred())
		Expect(zero.GetConfigValue("app.name")).To(Equal("zero-init"))

		type ExportedTarget struct {
			Name string
		}
		sub, err := zero.GetMapSubConfig("app")
		Expect(err).NotTo(HaveOccurred())
		target := &ExportedTarget{}
		Expect(sub.UnmarshalExported(target)).NotTo(HaveOccurred())
		Expect(target.Name).To(Equal("zero-init"))

		zero.Clear()
		Expect(config.GetConfigValidator(&zero)).To(BeIdenticalTo(v1))
		Expect(config.GetConfigLogger(&zero)).To(BeIdenticalTo(l1))
	})

	It("allocates typed-nil maps inside slices and rejects overflowing or excessive slice indices", func() {
		c := config.NewConfigFor(map[string]any{
			"a": []any{map[string]any(nil)},
		})
		Expect(c.AddConfigFS(fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: []byte("a[0].name = ok\n")},
		})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.GetConfigValue("a[0].name")).To(Equal("ok"))

		for _, huge := range []string{"a[9223372036854775807]=bad\n", "a[70000]=bad\n"} {
			cHuge := config.NewConfig()
			Expect(cHuge.AddConfigFS(fstest.MapFS{
				"app.properties": &fstest.MapFile{Data: []byte(huge)},
			})).NotTo(HaveOccurred())
			err := cHuge.InitConfig()
			Expect(err).To(HaveOccurred(), huge)
			Expect(err.Name()).To(Equal("InvalidPathError"), huge)
		}
	})

	It("decodes Unicode surrogate pairs and brackets escaped non-word key segments in .properties", func() {
		fsys := fstest.MapFS{
			"app.properties": &fstest.MapFile{
				Data: []byte(strings.Join([]string{
					`app.emoji = \uD83D\uDE00`,
					`app.lone = \uD83D\u0041`,
					`my\ key = space-val`,
					`my\:key = colon-val`,
					`my\=key = eq-val`,
					`my\ list[0].label = nested-ok`,
					`server.max-conns = 10`,
					`my-list[0].name = hyphen-slice`,
					`rays.logging.loggers.myrepo/myapp/ = DEBUG`,
				}, "\n")),
			},
		}

		c := config.NewConfig()
		Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.GetConfigValue("app.emoji")).To(Equal("😀"))
		Expect(c.GetConfigValue("app.lone")).To(Equal("\uFFFDA"))
		Expect(c.GetConfigValue("[my key]")).To(Equal("space-val"))
		Expect(c.GetConfigValue("[my:key]")).To(Equal("colon-val"))
		Expect(c.GetConfigValue("[my=key]")).To(Equal("eq-val"))
		Expect(c.GetConfigValue("[my list][0].label")).To(Equal("nested-ok"))
		Expect(c.GetConfigValue("server.[max-conns]")).To(Equal("10"))
		Expect(c.GetConfigValue("[my-list][0].name")).To(Equal("hyphen-slice"))
		Expect(c.GetConfigValue("rays.logging.loggers.[myrepo/myapp/]")).To(Equal("DEBUG"))

		// Stray unescaped closing bracket in a .properties key is still rejected
		cBad := config.NewConfig()
		Expect(cBad.AddConfigFS(fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: []byte("port]=8080\n")},
		})).NotTo(HaveOccurred())
		badErr := cBad.InitConfig()
		Expect(badErr).To(HaveOccurred())
		Expect(badErr.Name()).To(Equal("InvalidPathError"))
	})

	It("supports escaped literal brackets and backslashes in .properties keys while rejecting malformed unescaped brackets", func() {
		raw := strings.Join([]string{
			`a\[b\] = both`,
			`a\]b = right`,
			`a\[b = left`,
			`\[east\] = wrapped`,
			`\[ = open`,
			`\] = close`,
			`u\u005Bk\u005D = unicode-brackets`,
			`a\\b = backslash`,
			`\\ = slash-only`,
			`a\\\[b\] = slash-and-brackets`,
			`a\\[0] = slash-slice`,
			`a\[0\][1].name = bracket-slice-nested`,
			`a\.b\[c\][0] = dot-and-bracket-slice`,
			`[in\[br\]] = inside-brackets`,
			`[in\\br] = inside-slash`,
			`[\[] = explicit-open`,
			`[\]] = explicit-close`,
			`[\\] = explicit-slash`,
		}, "\n")

		fsys := fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: []byte(raw)},
		}

		var parsed []core.KeyValueEntry[string, string]
		loader := &config.PropertiesConfigFSLoader{}
		Expect(loader.ParseKeyValueFilesystem(fsys, func(entries []core.KeyValueEntry[string, string], _ string) lang.Error {
			parsed = entries
			return nil
		})).NotTo(HaveOccurred())

		gotKeys := make([]string, 0, len(parsed))
		for _, e := range parsed {
			gotKeys = append(gotKeys, e.Key())
		}
		Expect(gotKeys).To(Equal([]string{
			`[a\[b\]]`,
			`[a\]b]`,
			`[a\[b]`,
			`[\[east\]]`,
			`[\[]`,
			`[\]]`,
			`[u\[k\]]`,
			`[a\\b]`,
			`[\\]`,
			`[a\\\[b\]]`,
			`[a\\][0]`,
			`[a\[0\]][1].name`,
			`[a.b\[c\]][0]`,
			`[in\[br\]]`,
			`[in\\br]`,
			`[\[]`,
			`[\]]`,
			`[\\]`,
		}))

		c := config.NewConfig()
		Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.GetConfigValue(`[a\[b\]]`)).To(Equal("both"))
		Expect(c.GetConfigValue(`[a\]b]`)).To(Equal("right"))
		Expect(c.GetConfigValue(`[a\[b]`)).To(Equal("left"))
		Expect(c.GetConfigValue(`[\[east\]]`)).To(Equal("wrapped"))
		Expect(c.GetConfigValue(`[\[]`)).To(Equal("explicit-open"))
		Expect(c.GetConfigValue(`[\]]`)).To(Equal("explicit-close"))
		Expect(c.GetConfigValue(`[u\[k\]]`)).To(Equal("unicode-brackets"))
		Expect(c.GetConfigValue(`[a\\b]`)).To(Equal("backslash"))
		Expect(c.GetConfigValue(`[\\]`)).To(Equal("explicit-slash"))
		Expect(c.GetConfigValue(`[a\\\[b\]]`)).To(Equal("slash-and-brackets"))
		Expect(c.GetConfigValue(`[a\\][0]`)).To(Equal("slash-slice"))
		Expect(c.GetConfigValue(`[a\[0\]][1].name`)).To(Equal("bracket-slice-nested"))
		Expect(c.GetConfigValue(`[a.b\[c\]][0]`)).To(Equal("dot-and-bracket-slice"))
		Expect(c.GetConfigValue(`[in\[br\]]`)).To(Equal("inside-brackets"))
		Expect(c.GetConfigValue(`[in\\br]`)).To(Equal("inside-slash"))

		sub, err := c.GetSubConfig(`[a\[0\]][1]`)
		Expect(err).NotTo(HaveOccurred())
		Expect(sub.GetConfigValue("name")).To(Equal("bracket-slice-nested"))

		// Case-insensitive in-place override of YAML key containing brackets + AddOverride precedence
		cMerge := config.NewConfig()
		Expect(cMerge.AddConfigFS(fstest.MapFS{
			"app.yaml": &fstest.MapFile{
				Data: []byte("\"A[B]\":\n  Val: from-yaml\n  Other: keep\n"),
			},
			"app.properties": &fstest.MapFile{
				Data: []byte("a\\[b\\].val = from-props\n"),
			},
		})).NotTo(HaveOccurred())
		Expect(cMerge.AddOverride(`[a\[b\]].other`, "from-override")).NotTo(HaveOccurred())
		Expect(cMerge.InitConfig()).NotTo(HaveOccurred())
		Expect(cMerge.GetConfigValue(`[A\[B\]].Val`)).To(Equal("from-props"))
		Expect(cMerge.GetConfigValue(`[A\[B\]].Other`)).To(Equal("from-override"))
		_, dupErr := cMerge.GetConfigValue(`[a\[b\]].val`)
		Expect(dupErr).To(HaveOccurred())

		// Malformed unescaped brackets remain rejected with InvalidPathError
		malformed := []string{
			"port]=8080\n",
			"a-b]=1\n",
			`a\[b]=1` + "\n",
			`a]\[b=1` + "\n",
			"]a-b=1\n",
			"[a[b]]=1\n",
			"[unclosed=1\n",
			"books[foo]=x\n",
			"books[a[0]]=x\n",
			`books[\[0\]]=x` + "\n",
		}
		for _, body := range malformed {
			cBad := config.NewConfig()
			Expect(cBad.AddConfigFS(fstest.MapFS{
				"app.properties": &fstest.MapFile{Data: []byte(body)},
			})).NotTo(HaveOccurred())
			badErr := cBad.InitConfig()
			Expect(badErr).To(HaveOccurred(), body)
			Expect(badErr.Name()).To(Equal("InvalidPathError"), body)
		}
	})

	It("handles large flat .properties maps efficiently with O(N) case-fold indexing", func() {
		var b bytes.Buffer
		for i := range 2000 {
			fmt.Fprintf(&b, "flat.key_%d = val_%d\n", i, i)
		}
		b.WriteString("flat.KEY_42 = updated_42\n")

		c := config.NewConfig()
		Expect(c.AddConfigFS(fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: b.Bytes()},
		})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.GetConfigValue("flat.key_0")).To(Equal("val_0"))
		Expect(c.GetConfigValue("flat.key_42")).To(Equal("updated_42"))
		Expect(c.GetConfigValue("flat.key_1999")).To(Equal("val_1999"))
	})

	It("rolls back result and derived profiles when a profile operation fails so retries succeed", func() {
		fsys := fstest.MapFS{
			"app.properties": &fstest.MapFile{
				Data: []byte("rays.profiles.active = dev\na = scalar\n"),
			},
			"app-dev.properties": &fstest.MapFile{
				Data: []byte("name = dev\na.b = conflict\n"),
			},
			"app-prod.properties": &fstest.MapFile{
				Data: []byte("name = prod\n"),
			},
		}

		c := config.NewConfig()
		Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).To(HaveOccurred())

		// Partial profile data and derived profile must not leak after failure
		Expect(c.ActiveProfiles()).To(BeEmpty())
		_, nameErr := c.GetConfigValue("name")
		Expect(nameErr).To(HaveOccurred())

		// Overriding rays.profiles.active and retrying succeeds without requiring Clear()
		Expect(c.AddOverride("rays.profiles.active", "prod")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.ActiveProfiles()).To(Equal([]string{"prod"}))
		Expect(c.GetConfigValue("name")).To(Equal("prod"))
	})

	It("applies indexed overrides to CSV-backed scalar slices and rejects invalid whole-slice CSV overrides", func() {
		type SliceCfg struct {
			nums []int
		}

		c := config.NewConfigFor(map[string]any{
			"app": map[string]any{
				"nums": "bad, 2",
			},
		})
		Expect(c.AddOverride("app.nums.0", "1")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		sub, err := c.GetMapSubConfig("app")
		Expect(err).NotTo(HaveOccurred())
		cfg := &SliceCfg{}
		Expect(sub.Unmarshal(cfg)).NotTo(HaveOccurred())
		Expect(cfg.nums).To(Equal([]int{1, 2}))

		// Whole-slice override conversion failure returns an error
		cBadOv := config.NewConfigFor(map[string]any{
			"app": map[string]any{
				"nums": []any{1, 2},
			},
		})
		Expect(cBadOv.AddOverride("app.nums", "1, nope")).NotTo(HaveOccurred())
		Expect(cBadOv.InitConfig()).NotTo(HaveOccurred())
		subBad, err := cBadOv.GetMapSubConfig("app")
		Expect(err).NotTo(HaveOccurred())
		Expect(subBad.Unmarshal(&SliceCfg{})).To(HaveOccurred())
	})

	It("lets programmatic LoadConfig and LoadConfigForProfile override duplicated defaults", func() {
		c := config.NewConfig()
		Expect(c.LoadDefaultConfig(map[string]any{
			"defaults": map[string]any{
				"value": "default",
				"only":  "from-default",
			},
		})).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfig("defaults", "app")).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("defaults", "prof", "dev")).NotTo(HaveOccurred())
		Expect(c.LoadConfig(map[string]any{
			"app": map[string]any{"value": "explicit-base"},
		})).NotTo(HaveOccurred())
		Expect(c.LoadConfigForProfile(map[string]any{
			"prof": map[string]any{"value": "explicit-profile"},
		}, "dev")).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.GetConfigValue("app.value")).To(Equal("explicit-base"))
		Expect(c.GetConfigValue("app.only")).To(Equal("from-default"))
		Expect(c.GetConfigValue("prof.value")).To(Equal("explicit-profile"))
		Expect(c.GetConfigValue("prof.only")).To(Equal("from-default"))
	})

	It("preserves Unicode case-fold equivalence, grows slices geometrically, and limits CSV splitting to scalar slices", func() {
		// Unicode simple-fold equivalence (Σ <-> ς)
		cFold := config.NewConfigFor(map[string]any{"Σ": "old"})
		Expect(cFold.AddConfigFS(fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: []byte("[ς] = new\n")},
		})).NotTo(HaveOccurred())
		Expect(cFold.InitConfig()).NotTo(HaveOccurred())
		Expect(cFold.GetConfigValue("[Σ]")).To(Equal("new"))

		// Sequential slice growth exercises both geometric reallocation and spare-capacity reuse
		var sliceBuf bytes.Buffer
		for i := range 20 {
			fmt.Fprintf(&sliceBuf, "seq[%d] = item-%d\n", i, i)
		}
		cSlice := config.NewConfig()
		Expect(cSlice.AddConfigFS(fstest.MapFS{
			"app.properties": &fstest.MapFile{Data: sliceBuf.Bytes()},
		})).NotTo(HaveOccurred())
		Expect(cSlice.InitConfig()).NotTo(HaveOccurred())
		Expect(cSlice.GetConfigValue("seq[0]")).To(Equal("item-0"))
		Expect(cSlice.GetConfigValue("seq[19]")).To(Equal("item-19"))

		// String-backed non-scalar slice fields (e.g. [][]int) remain unset instead of failing CSV conversion;
		// pointer scalar slices ([]*int) still decode CSV cleanly.
		type MixedSlices struct {
			matrix [][]int
			ptrs   []*int
		}
		cMixed := config.NewConfigFor(map[string]any{
			"matrix": "1,2",
			"ptrs":   "3, 4",
		})
		Expect(cMixed.InitConfig()).NotTo(HaveOccurred())
		mixed := &MixedSlices{}
		Expect(cMixed.Unmarshal(mixed)).NotTo(HaveOccurred())
		Expect(mixed.matrix).To(BeNil())
		Expect(mixed.ptrs).To(HaveLen(2))
		Expect(*mixed.ptrs[0]).To(Equal(3))
		Expect(*mixed.ptrs[1]).To(Equal(4))

		// Unmarshaling into []any / [][]any clones nested maps and slices so mutations do not leak back to Config
		type AnySlices struct {
			Items  []any
			Matrix [][]any
		}
		cIso := config.NewConfigFor(map[string]any{
			"items":  []any{map[string]any{"name": "original"}},
			"matrix": []any{[]any{"cell"}},
		})
		Expect(cIso.InitConfig()).NotTo(HaveOccurred())
		iso := &AnySlices{}
		Expect(cIso.UnmarshalExported(iso)).NotTo(HaveOccurred())
		iso.Items[0].(map[string]any)["name"] = "mutated"
		iso.Matrix[0][0] = "changed"
		Expect(cIso.GetConfigValue("items[0].name")).To(Equal("original"))
		Expect(cIso.GetConfigValue("matrix[0][0]")).To(Equal("cell"))
	})
})
