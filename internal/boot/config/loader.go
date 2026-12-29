package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"slices"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// parserRegistry holds discovered tree and key-value configuration parsers in deterministic
// precedence order (JSON -> YAML -> custom ConfigurationParsers -> Properties -> custom KeyValueConfigurationParsers).
type parserRegistry struct {
	treeParsers []ConfigurationParser
	kvParsers   []KeyValueConfigurationParser
}

var (
	jsonLoaderType       = reflect.TypeFor[*JsonConfigFSLoader]()
	yamlLoaderType       = reflect.TypeFor[*YamlConfigFSLoader]()
	propertiesLoaderType = reflect.TypeFor[*PropertiesConfigFSLoader]()
)

func treeParserPriority(t reflect.Type) int {
	switch t {
	case jsonLoaderType:
		return 0
	case yamlLoaderType:
		return 1
	default:
		return 2
	}
}

func kvParserPriority(t reflect.Type) int {
	if t == propertiesLoaderType {
		return 0
	}
	return 1
}

func compareParserTypes(a, b reflect.Type, priority func(reflect.Type) int) int {
	if c := cmp.Compare(priority(a), priority(b)); c != 0 {
		return c
	}
	aKey := a.Elem().PkgPath() + "." + a.Elem().Name()
	bKey := b.Elem().PkgPath() + "." + b.Elem().Name()
	return cmp.Compare(aKey, bKey)
}

// discoverParsers discovers all registered ConfigurationParser and KeyValueConfigurationParser
// implementations and sorts them into deterministic precedence order.
func discoverParsers() *parserRegistry {
	treeTypes := DefaultTypeCache.FindTypesImplementing[ConfigurationParser]()
	slices.SortFunc(treeTypes, func(a, b reflect.Type) int {
		return compareParserTypes(a, b, treeParserPriority)
	})
	treeParsers := make([]ConfigurationParser, 0, len(treeTypes))
	for _, t := range treeTypes {
		treeParsers = append(treeParsers, reflect.New(t.Elem()).Interface().(ConfigurationParser))
	}

	kvTypes := DefaultTypeCache.FindTypesImplementing[KeyValueConfigurationParser]()
	slices.SortFunc(kvTypes, func(a, b reflect.Type) int {
		return compareParserTypes(a, b, kvParserPriority)
	})
	kvParsers := make([]KeyValueConfigurationParser, 0, len(kvTypes))
	for _, t := range kvTypes {
		kvParsers = append(kvParsers, reflect.New(t.Elem()).Interface().(KeyValueConfigurationParser))
	}

	return &parserRegistry{
		treeParsers: treeParsers,
		kvParsers:   kvParsers,
	}
}

// scanFS runs all discovered tree parsers followed by all discovered key-value parsers against fsys,
// forwarding each parsed map to onTree and each property batch to onKV.
func (this *parserRegistry) scanFS(
	fsys fs.FS,
	onTree func(m map[string]any, profile string),
	onKV func(entries []KeyValueEntry[string, string], profile string) Error,
) Error {
	for _, parser := range this.treeParsers {
		if err := parser.ParseConfigurationFilesystem(fsys, onTree); err != nil {
			return err
		}
	}
	for _, parser := range this.kvParsers {
		if err := parser.ParseKeyValueFilesystem(fsys, onKV); err != nil {
			return err
		}
	}
	return nil
}

// walkConfigFS walks fsys, reads every regular file whose name matches pattern, and invokes onFile
// with the file path, extracted optional profile name, and raw file bytes.
func walkConfigFS(fsys fs.FS, pattern *regexp.Regexp, onFile func(path, profile string, data []byte) error) Error {
	err := fs.WalkDir(fsys, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}

		m := pattern.FindStringSubmatch(entry.Name())
		if len(m) == 0 {
			services.Get().Logger.Debug("Unable to load configuration file", "name", entry.Name())
			return nil
		}

		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		return onFile(path, m[1], data)
	})
	if err != nil {
		if langErr, ok := errors.AsType[Error](err); ok {
			return langErr
		}
		return NewErrorFrom(err)
	}
	return nil
}
