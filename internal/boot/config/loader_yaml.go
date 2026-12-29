package config

import (
	"fmt"
	"io/fs"
	"regexp"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"gopkg.in/yaml.v3"
)

// yamlConfigFileRegexp matches YAML configuration file names and extracts optional profile names.
var yamlConfigFileRegexp = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*(?:-(.+))?\.ya?ml$`)

// YamlConfigFSLoader implements core.ConfigurationParser for YAML files located in an fs.FS.
type YamlConfigFSLoader struct{}

var _, _ = any(&YamlConfigFSLoader{}).(ConfigurationParser)

var _ ConfigurationParser = &YamlConfigFSLoader{}

// ParseConfigurationFilesystem walks fsys, unmarshaling any matching YAML configuration
// files and invoking loader with the parsed map and extracted profile name.
// Returns an error if filesystem walking, file reading, or YAML unmarshaling fails.
func (this *YamlConfigFSLoader) ParseConfigurationFilesystem(fsys fs.FS, loader func(m map[string]any, profile string)) Error {
	return walkConfigFS(fsys, yamlConfigFileRegexp, func(path, profile string, data []byte) error {
		cfg := map[string]any{}
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("unmarshal %s: %w", path, err)
		}
		services.Get().Logger.Info("Loading configuration", "path", path, "profile", profile)
		loader(cfg, profile)
		return nil
	})
}
