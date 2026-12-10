// Package config provides hierarchical application configuration loading,
// profile merging, overrides, type conversion, unmarshaling, and validation for Rays.
package config

import (
	"io/fs"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/util"
	"github.com/go-playground/validator/v10"
)

// re matches configuration path segments, supporting bracketed literal identifiers (e.g. "[eu-west-1]", "[foo.bar]") and words.
var re = regexp.MustCompile(`(\[[^\[\]]+\]|\w+)`)

// KeyNotFoundError represents an error when a requested configuration key path does not exist.
type KeyNotFoundError struct {
	*DefaultError
}

// NewKeyNotFoundError constructs a KeyNotFoundError for the given key and failing path component.
func NewKeyNotFoundError(key, component string) *KeyNotFoundError {
	return &KeyNotFoundError{NewError("KeyNotFoundError", "Key not found", "key", key, "components", component)}
}

// InvalidTypeKeyError represents an error when traversing a key path encounters an incompatible data type.
type InvalidTypeKeyError struct {
	*DefaultError
}

// NewInvalidTypeKeyError constructs an InvalidTypeKeyError for the given key and incompatible path component.
func NewInvalidTypeKeyError(key, component string) *InvalidTypeKeyError {
	return &InvalidTypeKeyError{NewError("InvalidTypeKeyError", "Key wrong type", "key", key, "components", component)}
}

// configDuplicator defines a configuration duplication rule from a source path to a destination path,
// optionally scoped to an active profile.
type configDuplicator struct {
	from    string
	to      string
	profile string
}

// Config manages hierarchical configuration data, profiles, defaults, overrides,
// and unmarshaling into strongly-typed structures.
type Config struct {
	logger          *logger.Logger
	validator       *validator.Validate
	config          HashMap[string, any]
	profileConfig   HashMap[string, HashMap[string, any]]
	overrides       HashMap[string, string]
	result          HashMap[string, any]
	defaultConfig   HashMap[string, any]
	profiles        []string
	defaultConfigFS []fs.FS
	duplicators     []configDuplicator
	configFS        []fs.FS
	lock            sync.Mutex
	initLock        sync.Mutex
	initialized     int32
}

// NewConfig initializes and returns an empty Config container with a default logger and validator.
func NewConfig() *Config {
	c := &Config{
		configFS:        []fs.FS{},
		config:          NewHashMap[string, any](),
		defaultConfigFS: []fs.FS{},
		defaultConfig:   NewHashMap[string, any](),
		duplicators:     []configDuplicator{},
		overrides:       NewHashMap[string, string](),
		profileConfig:   NewHashMap[string, HashMap[string, any]](),
		profiles:        []string{},
		result:          NewHashMap[string, any](),
		logger:          logger.NewLogger(),
	}
	c.initValidator()
	return c
}

// NewConfigFor constructs and returns a new Config preloaded with the given configuration map.
func NewConfigFor(m map[string]any) *Config {
	c := NewConfig()
	//nolint:errcheck // It will never occurre
	c.LoadConfig(m)
	return c
}

// newChildConfig creates an uninitialized child Config instance sharing this container's logger and validator.
func (this *Config) newChildConfig() *Config {
	return &Config{
		configFS:        []fs.FS{},
		config:          NewHashMap[string, any](),
		defaultConfigFS: []fs.FS{},
		defaultConfig:   NewHashMap[string, any](),
		duplicators:     []configDuplicator{},
		overrides:       NewHashMap[string, string](),
		profileConfig:   NewHashMap[string, HashMap[string, any]](),
		profiles:        []string{},
		result:          NewHashMap[string, any](),
		logger:          this.logger,
		validator:       this.validator,
	}
}

// SetLogger replaces the logger instance used by the configuration container if non-nil.
func (this *Config) SetLogger(l *logger.Logger) {
	if l != nil {
		this.logger = l
	}
}

// Clear clears the cached merged configuration results and resets the initialization state,
// allowing the configuration container to be re-initialized.
func (this *Config) Clear() {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.result.Clear()
	atomic.StoreInt32(&this.initialized, 0)
}

// getActiveConfig returns the active configuration map: the merged result map if initialized,
// or the raw config map otherwise.
func (this *Config) getActiveConfig() HashMap[string, any] {
	if this.result.Size() > 0 {
		return this.result
	}
	return this.config
}

// Reset clears all configurations, profiles, overrides, registered filesystems, and cached state.
func (this *Config) Reset() {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.profiles = []string{}
	this.config.Clear()
	this.result.Clear()
	this.overrides.Clear()
	this.configFS = []fs.FS{}
	this.defaultConfig.Remove("test")
	this.defaultConfigFS = slices.DeleteFunc(this.defaultConfigFS, func(f fs.FS) bool {
		info, err := fs.Stat(f, "testdata")

		// If there is no error and the file is a directory, return true to DELETE it.
		return err == nil && info.IsDir()
	})
	this.initialized = 0
}

// AddOverride registers a key-value override that takes precedence over loaded configuration values.
// Returns an error if the container has already been initialized.
func (this *Config) AddOverride(key, value string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	keys := []string{}
	for _, match := range re.FindAllStringSubmatch(key, -1) {
		keys = append(keys, this.normalizeOverrideSegment(match[1]))
	}
	this.overrides.Put(strings.Join(keys, "."), value)
	return nil
}

// AddConfigFS registers a filesystem to load configuration files from during initialization.
// Returns an error if the container has already been initialized.
func (this *Config) AddConfigFS(fsys fs.FS) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.configFS = append(this.configFS, fsys)
	return nil
}

// AddDefaultConfigFS registers a filesystem providing default fallback configuration files.
// Returns an error if the container has already been initialized.
func (this *Config) AddDefaultConfigFS(fsys fs.FS) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.defaultConfigFS = append(this.defaultConfigFS, fsys)
	return nil
}

// loadDefaultConfig merges raw default configuration values into the default configuration map.
func (this *Config) loadDefaultConfig(config map[string]any) {
	this.defaultConfig.Merge(NewHashMapFor(config))
}

// LoadDefaultConfig merges default fallback configuration values into the container.
// Returns an error if the container has already been initialized.
func (this *Config) LoadDefaultConfig(config map[string]any) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.loadDefaultConfig(config)
	return nil
}

// loadDefaultConfigAt merges default configuration values nested under a dot-delimited root key path.
func (this *Config) loadDefaultConfigAt(config map[string]any, root string) {
	elems := strings.Split(root, ".")
	for _, e := range slices.Backward(elems) {
		config = map[string]any{e: config}
	}
	this.loadDefaultConfig(config)
}

// LoadDefaultConfigAt merges default configuration values nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized.
func (this *Config) LoadDefaultConfigAt(config map[string]any, root string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.loadDefaultConfigAt(config, root)
	return nil
}

// CopyDefaultConfig registers a duplication rule copying default configuration from one path to another.
// Returns an error if the container has already been initialized.
func (this *Config) CopyDefaultConfig(from, to string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.duplicators = append(this.duplicators, configDuplicator{
		from: from,
		to:   to,
	})
	return nil
}

// CopyDefaultConfigForProfile registers a duplication rule copying default configuration for a specific profile.
// Returns an error if the container has already been initialized.
func (this *Config) CopyDefaultConfigForProfile(from, to, profile string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.duplicators = append(this.duplicators, configDuplicator{
		from:    from,
		to:      to,
		profile: profile,
	})
	return nil
}

// loadConfig merges configuration entries into the raw configuration map and active result map.
func (this *Config) loadConfig(config map[string]any) {
	this.config.Merge(NewHashMapFor(config))
	if this.result.Size() > 0 {
		this.result.Merge(NewHashMapFor(this.deepCloneMap(config)))
	}
}

// LoadConfig merges application configuration values into the container.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfig(config map[string]any) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.loadConfig(config)
	return nil
}

// loadConfigAt merges configuration values nested under a dot-delimited root key path.
func (this *Config) loadConfigAt(config map[string]any, root string) {
	elems := strings.Split(root, ".")
	for _, e := range slices.Backward(elems) {
		config = map[string]any{e: config}
	}
	this.loadConfig(config)
}

// LoadConfigAt merges configuration values nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfigAt(config map[string]any, root string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.loadConfigAt(config, root)
	return nil
}

// loadConfigForProfile merges configuration values under the specified profile name.
func (this *Config) loadConfigForProfile(config map[string]any, profile string) {
	if p, ok := this.profileConfig.Get(profile).Get(); !ok {
		this.profileConfig.Put(profile, NewHashMapFor(config))
	} else {
		p.Merge(NewHashMapFor(config))
	}
}

// LoadConfigForProfile merges configuration values for a specific profile into the container.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfigForProfile(config map[string]any, profile string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.loadConfigForProfile(config, profile)
	return nil
}

// loadConfigForProfileAt merges configuration values for a profile nested under a dot-delimited root key path.
func (this *Config) loadConfigForProfileAt(config map[string]any, profile, root string) {
	elems := strings.Split(root, ".")
	for _, e := range slices.Backward(elems) {
		config = map[string]any{e: config}
	}
	this.loadConfigForProfile(config, profile)
}

// LoadConfigForProfileAt merges configuration values for a profile nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfigForProfileAt(config map[string]any, profile, root string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.loadConfigForProfileAt(config, profile, root)
	return nil
}

// SetActiveProfiles configures the list of active profile names to activate during initialization.
// Returns an error if the container has already been initialized.
func (this *Config) SetActiveProfiles(profiles []string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.profiles = profiles
	return nil
}

// ActiveProfiles returns the slice of active configuration profile names.
func (this *Config) ActiveProfiles() []string {
	return this.profiles
}

// GetConfigValue retrieves a string configuration value by dot-notated key path,
// applying registered overrides and converting the value to string.
func (this *Config) GetConfigValue(key string) (string, Error) {
	keys := []string{}
	for _, match := range re.FindAllStringSubmatch(key, -1) {
		keys = append(keys, match[1])
	}
	if len(keys) == 0 {
		return "", NewKeyNotFoundError(key, key)
	}

	if len(keys) == 1 {
		k := keys[0]
		k, _ = strings.CutPrefix(k, "[")
		k, _ = strings.CutSuffix(k, "]")
		override := this.normalizeOverrideSegment(k)
		v, ok := this.getActiveConfig().Get(k).Get()
		if !ok {
			this.logger.Debug("GetConfigValue: last key failed")
			return "", NewKeyNotFoundError(key, keys[0])
		}
		if o, ok := this.overrides.Get(override).Get(); ok {
			v = o
		}
		val, err := this.convert(v, reflect.TypeFor[string]())
		if err != nil {
			return "", err
		}
		return val.String(), nil
	}
	c, err := this.GetSubConfig(strings.Join(keys[:len(keys)-1], "."))
	if err != nil {
		err.LogError()
		return "", err
	}

	return c.GetConfigValue(keys[len(keys)-1])
}

// deepCloneMap returns an independent deep copy of the provided string-to-any map,
// cloning any nested maps or slices recursively.
func (this *Config) deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	cp := make(map[string]any, len(m))
	for k, v := range m {
		cp[k] = this.deepCloneValue(v)
	}
	return cp
}

// deepCloneSlice returns an independent deep copy of the provided slice,
// cloning any nested maps or slices recursively.
func (this *Config) deepCloneSlice(s []any) []any {
	if s == nil {
		return nil
	}
	cp := make([]any, len(s))
	for i, v := range s {
		cp[i] = this.deepCloneValue(v)
	}
	return cp
}

// deepCloneValue returns a deep copy of v if v is a map[string]any or []any,
// or returns v unaltered if it is an immutable scalar type.
func (this *Config) deepCloneValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return this.deepCloneMap(val)
	case []any:
		return this.deepCloneSlice(val)
	default:
		return v
	}
}

// getMapValue recursively traverses nested maps and slices in m along the parsed key path segments.
func (this *Config) getMapValue(m map[string]any, keys []string, fullKey string) (map[string]any, Error) {
	if len(keys) == 0 {
		return nil, NewKeyNotFoundError(fullKey, fullKey)
	}
	k := keys[0]
	k, _ = strings.CutPrefix(k, "[")
	k, _ = strings.CutSuffix(k, "]")
	v, ok := m[k]
	if !ok {
		return nil, NewKeyNotFoundError(keys[0], fullKey)
	}
	if val, ok := v.(map[string]any); ok {
		if len(keys) > 1 {
			return this.getMapValue(val, keys[1:], fullKey)
		}
		return val, nil
	}
	if val, ok := v.([]any); ok {
		if len(keys) == 1 {
			// Unmarshal will always show the last key
			return map[string]any{k: val}, nil
		}
		k = keys[1]
		k, _ = strings.CutPrefix(k, "[")
		k, _ = strings.CutSuffix(k, "]")
		if idx, err := strconv.Atoi(k); err == nil {
			if idx < 0 || idx >= len(val) {
				return nil, NewKeyNotFoundError(keys[1], fullKey)
			}
			// GetConfigValue needs this.
			return this.getMapValue(map[string]any{k: val[idx]}, keys[1:], fullKey)
		}
		return nil, NewInvalidTypeKeyError(keys[0], fullKey)
	}
	return nil, NewInvalidTypeKeyError(keys[0], fullKey)
}

// copyOverridesWithPrefix copies overrides matching prefix from this container into target,
// stripping prefix from each copied override key.
func (this *Config) copyOverridesWithPrefix(target *Config, prefix string) {
	for k, v := range this.overrides.Iterator() {
		if p := String(k); p.StartsWith(prefix) {
			target.overrides.Put(Strings(p).TrimPrefix(prefix), v)
		}
	}
}

// normalizeOverrideSegment formats a single literal path segment into the canonical
// lowercase form used when registering and matching overrides.
func (this *Config) normalizeOverrideSegment(segment string) string {
	segment, _ = strings.CutPrefix(segment, "[")
	segment, _ = strings.CutSuffix(segment, "]")
	lower := String(segment).ToLowerCase().String()
	if this.needsBracketedSegment(lower) {
		return "[" + lower + "]"
	}
	return lower
}

// needsBracketedSegment reports whether a segment must be bracket-quoted in override keys
// (numeric indices/keys or keys containing non-word characters such as hyphens, spaces, or dots).
func (this *Config) needsBracketedSegment(segment string) bool {
	if _, err := strconv.Atoi(segment); err == nil {
		return true
	}
	for _, r := range segment {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return true
		}
	}
	return false
}

// newSubConfigFromMap creates an isolated child Config from a literal map entry,
// deep-cloning its backing map and propagating overrides scoped to key.
func (this *Config) newSubConfigFromMap(key string, m map[string]any) *Config {
	s := this.newChildConfig()
	s.config = NewHashMapFor(this.deepCloneMap(m))
	s.result = NewHashMapFor(this.deepCloneMap(m))
	prefix := this.normalizeOverrideSegment(key) + "."
	this.copyOverridesWithPrefix(s, prefix)
	return s
}

// GetSubConfig extracts and returns an isolated sub-configuration rooted at the specified
// dot-separated key path, deep-cloning backing maps and propagating matching prefix overrides.
func (this *Config) GetSubConfig(key string) (*Config, Error) {
	keys := []string{}
	for _, match := range re.FindAllStringSubmatch(key, -1) {
		keys = append(keys, match[1])
	}

	c, err := this.getMapValue(this.getActiveConfig().Map(), keys, key)
	if err != nil {
		return this.newChildConfig(), err
	}
	s := this.newChildConfig()
	s.config = NewHashMapFor(this.deepCloneMap(c))
	s.result = NewHashMapFor(this.deepCloneMap(c))
	normalized := make([]string, len(keys))
	for i, k := range keys {
		normalized[i] = this.normalizeOverrideSegment(k)
	}
	prefix := strings.Join(normalized, ".") + "."
	this.copyOverridesWithPrefix(s, prefix)
	return s, nil
}

// InitConfig executes configuration initialization:
// 1. Invokes all discovered ConfigurationParser instances on default and application filesystems.
// 2. Merges default configurations, copies duplicated subtrees, and merges base configs.
// 3. Merges active profile configurations into the final result map.
//
// Returns an error if the container has already been initialized.
func (this *Config) InitConfig() Error {
	this.initLock.Lock()
	defer this.initLock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	this.lock.Lock()
	defer this.lock.Unlock()
	// 1. Loading default [core.ConfigurationParser]
	// configLoaders := []reflect.Type{reflect.TypeFor[*YamlConfigFSLoader]()}
	configLoaders := FindTypesImplementingInterface(reflect.TypeFor[ConfigurationParser]())
	for _, l := range configLoaders {
		if loader, ok := reflect.New(l.Elem()).Interface().(ConfigurationParser); ok {
			for _, f := range this.defaultConfigFS {
				if err := loader.ParseConfigurationFilesystem(f, func(m map[string]any, _ string) {
					this.loadDefaultConfig(m)
				}); err != nil {
					return err
				}
			}
		}
	}
	for _, l := range configLoaders {
		if loader, ok := reflect.New(l.Elem()).Interface().(ConfigurationParser); ok {
			for _, f := range this.configFS {
				if err := loader.ParseConfigurationFilesystem(f, func(m map[string]any, profile string) {
					if profile == "" {
						this.loadConfig(m)
					} else {
						this.loadConfigForProfile(m, profile)
					}
				}); err != nil {
					return err
				}
			}
		}
	}
	config := NewHashMap[string, any]()
	config.Merge(this.defaultConfig)
	for _, duplicate := range this.duplicators {
		err := Try(func() {
			tmp := this.newChildConfig()
			tmp.loadConfig(config.Map())
			source := RaiseVal(tmp.GetSubConfig(duplicate.from))
			if duplicate.profile == "" {
				this.loadConfigAt(source.config.Map(), duplicate.to)
			} else {
				this.loadConfigForProfileAt(source.config.Map(), duplicate.profile, duplicate.to)
			}
			RaiseNilErr(nil)
		})
		if err != nil {
			err.LogError()
		}
	}
	baseConfig := NewHashMapFor(this.deepCloneMap(this.config.Map()))
	config.Merge(baseConfig)
	this.result = config
	for _, profile := range this.profiles {
		if profileConfig, ok := this.profileConfig.Get(profile).Get(); ok {
			this.result.Merge(NewHashMapFor(this.deepCloneMap(profileConfig.Map())))
		}
	}
	this.logger.Debug("Config::Post-Initialize", "config", this.result)
	atomic.StoreInt32(&this.initialized, 1)
	return nil
}

// isInitialized reports whether InitConfig has already been successfully executed on this container.
func (this *Config) isInitialized() bool {
	return atomic.CompareAndSwapInt32(&this.initialized, 1, 1)
}
