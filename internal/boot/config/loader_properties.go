package config

import (
	"fmt"
	"io/fs"
	"regexp"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// propertiesConfigFileRegexp matches Java .properties configuration file names and extracts optional profile names.
var propertiesConfigFileRegexp = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*(?:-(.+))?\.properties$`)

// PropertiesConfigFSLoader implements core.KeyValueConfigurationParser for Java .properties files located in an fs.FS.
type PropertiesConfigFSLoader struct{}

var _, _ = any(&PropertiesConfigFSLoader{}).(KeyValueConfigurationParser)

var _ KeyValueConfigurationParser = &PropertiesConfigFSLoader{}

// ParseKeyValueFilesystem walks fsys, parsing matching .properties files and invoking loader
// with ordered key-value entries and the extracted profile name.
func (this *PropertiesConfigFSLoader) ParseKeyValueFilesystem(fsys fs.FS, loader func(entries []KeyValueEntry[string, string], profile string) Error) Error {
	return walkConfigFS(fsys, propertiesConfigFileRegexp, func(path, profile string, data []byte) error {
		entries, err := parseProperties(data)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		services.Get().Logger.Info("Loading configuration", "path", path, "profile", profile)
		return loader(entries, profile)
	})
}
