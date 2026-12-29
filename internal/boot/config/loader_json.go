package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// jsonConfigFileRegexp matches JSON configuration file names and extracts optional profile names.
var jsonConfigFileRegexp = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*(?:-(.+))?\.json$`)

// JsonConfigFSLoader implements core.ConfigurationParser for JSON files located in an fs.FS.
type JsonConfigFSLoader struct{}

var _, _ = any(&JsonConfigFSLoader{}).(ConfigurationParser)

var _ ConfigurationParser = &JsonConfigFSLoader{}

// ParseConfigurationFilesystem walks fsys, unmarshaling any matching JSON configuration
// object files (with integer/number precision preserved) and invoking loader with the
// parsed map and extracted profile name.
func (this *JsonConfigFSLoader) ParseConfigurationFilesystem(fsys fs.FS, loader func(m map[string]any, profile string)) Error {
	return walkConfigFS(fsys, jsonConfigFileRegexp, func(path, profile string, data []byte) error {
		cfg, err := parseJSONConfig(path, data)
		if err != nil {
			return err
		}
		services.Get().Logger.Info("Loading configuration", "path", path, "profile", profile)
		loader(cfg, profile)
		return nil
	})
}

func parseJSONConfig(path string, data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var raw any
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("unmarshal %s: %w", path, err)
	}

	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("unmarshal %s: unexpected trailing JSON content", path)
	}

	root, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unmarshal %s: root JSON value must be an object", path)
	}
	return normalizeJSONMap(root), nil
}

func normalizeJSONMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = normalizeJSONValue(v)
	}
	return out
}

func normalizeJSONValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return normalizeJSONMap(val)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = normalizeJSONValue(elem)
		}
		return out
	case json.Number:
		return normalizeJSONNumber(val)
	default:
		return val
	}
}

func normalizeJSONNumber(n json.Number) any {
	s := n.String()
	if !strings.ContainsAny(s, ".eE") {
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v
		}
		if v, err := strconv.ParseUint(s, 10, 64); err == nil {
			return v
		}
	}
	if v, err := n.Float64(); err == nil {
		return v
	}
	return s
}
