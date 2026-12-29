// Package config provides hierarchical application configuration loading,
// profile merging, overrides, type conversion, unmarshaling, and validation for Rays.
package config

import (
	"io/fs"
	"reflect"
	"sync"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/pkg/i18n"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/util"
)

// Config is the facade coordinating hierarchical configuration data, profiles, defaults,
// overrides, type conversion, unmarshaling, and validation via internal sub-objects.
type Config struct {
	converter   valueConverter
	state       *configState
	store       *configStore
	overrides   *overrideStore
	validator   *configValidator
	unmarshaler *configUnmarshaler
	initOnce    sync.Once
}

// NewConfig initializes and returns an empty Config container with a default logger and validator.
func NewConfig() *Config {
	c := &Config{}
	c.ensureReady()
	return c
}

// NewConfigFor constructs and returns a new Config preloaded with the given configuration map.
func NewConfigFor(m map[string]any) *Config {
	c := NewConfig()
	//nolint:errcheck // Loading before initialization cannot fail.
	c.LoadConfig(m)
	return c
}

// ensureReady lazily initializes all internal sub-objects once so zero-value Config
// instances behave safely and preserve the same component instances across calls.
func (this *Config) ensureReady() {
	this.initOnce.Do(func() {
		this.state = newConfigState(logger.NewLogger())
		this.store = newConfigStore(this.state)
		this.overrides = newOverrideStore(this.state)
		this.validator = newConfigValidator()
		this.unmarshaler = newConfigUnmarshaler(this.store, this.overrides, this.validator)
	})
}

// newChildConfig creates an uninitialized child Config instance sharing this container's logger and validator.
func (this *Config) newChildConfig() *Config {
	state := newConfigState(this.state.getLogger())
	store := newConfigStore(state)
	overrides := newOverrideStore(state)
	c := &Config{
		state:       state,
		store:       store,
		overrides:   overrides,
		validator:   this.validator,
		unmarshaler: newConfigUnmarshaler(store, overrides, this.validator),
	}
	c.initOnce.Do(func() {})
	return c
}

// SetLogger replaces the logger instance used by the configuration container if non-nil.
func (this *Config) SetLogger(l *logger.Logger) {
	this.ensureReady()
	this.state.setLogger(l)
}

// SetValidator replaces the MessageSourceValidator instance used by the configuration container if non-nil.
func (this *Config) SetValidator(v i18n.MessageSourceValidator) {
	this.ensureReady()
	this.validator.set(v)
}

// Clear clears the cached merged configuration results and resets the initialization state,
// allowing the configuration container to be re-initialized. Profiles resolved from
// "rays.profiles.active" are cleared so they are re-evaluated on the next InitConfig,
// while profiles set explicitly via SetActiveProfiles are preserved.
func (this *Config) Clear() {
	this.ensureReady()
	this.store.clear()
}

// Reset clears all configurations, profiles, overrides, registered filesystems, and cached state.
func (this *Config) Reset() {
	this.ensureReady()
	this.store.reset(this.overrides)
}

// AddOverride registers a key-value override that takes precedence over loaded configuration values.
// Returns an error if the container has already been initialized or if key is not a valid path.
func (this *Config) AddOverride(key, value string) Error {
	this.ensureReady()
	return this.overrides.add(key, value)
}

// AddConfigFS registers a filesystem to load configuration files from during initialization.
// Returns an error if the container has already been initialized.
func (this *Config) AddConfigFS(fsys fs.FS) Error {
	this.ensureReady()
	return this.store.addConfigFS(fsys)
}

// AddDefaultConfigFS registers a filesystem providing default fallback configuration files.
// Returns an error if the container has already been initialized.
func (this *Config) AddDefaultConfigFS(fsys fs.FS) Error {
	this.ensureReady()
	return this.store.addDefaultConfigFS(fsys)
}

// LoadDefaultConfig merges default fallback configuration values into the container.
// Returns an error if the container has already been initialized.
func (this *Config) LoadDefaultConfig(cfg map[string]any) Error {
	this.ensureReady()
	return this.store.loadDefaultConfig(cfg)
}

// LoadDefaultConfigAt merges default configuration values nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized.
func (this *Config) LoadDefaultConfigAt(cfg map[string]any, root string) Error {
	this.ensureReady()
	return this.store.loadDefaultConfigAt(cfg, root)
}

// CopyDefaultConfig registers a duplication rule copying default configuration from one path to another.
// Returns an error if the container has already been initialized or if from is not a valid path.
func (this *Config) CopyDefaultConfig(from, to string) Error {
	this.ensureReady()
	return this.store.copyDefaultConfig(from, to, "")
}

// CopyDefaultConfigForProfile registers a duplication rule copying default configuration for a specific profile.
// Returns an error if the container has already been initialized or if from is not a valid path.
func (this *Config) CopyDefaultConfigForProfile(from, to, profile string) Error {
	this.ensureReady()
	return this.store.copyDefaultConfig(from, to, profile)
}

// LoadConfig merges application configuration values into the container.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfig(cfg map[string]any) Error {
	this.ensureReady()
	return this.store.loadConfig(cfg)
}

// LoadConfigAt merges configuration values nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfigAt(cfg map[string]any, root string) Error {
	this.ensureReady()
	return this.store.loadConfigAt(cfg, root)
}

// LoadConfigForProfile merges configuration values for a specific profile into the container.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfigForProfile(cfg map[string]any, profile string) Error {
	this.ensureReady()
	return this.store.loadConfigForProfile(cfg, profile)
}

// LoadConfigForProfileAt merges configuration values for a profile nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized.
func (this *Config) LoadConfigForProfileAt(cfg map[string]any, profile, root string) Error {
	this.ensureReady()
	return this.store.loadConfigForProfileAt(cfg, profile, root)
}

// SetActiveProfiles configures the list of active profile names to activate during initialization.
// Returns an error if the container has already been initialized.
func (this *Config) SetActiveProfiles(profiles []string) Error {
	this.ensureReady()
	return this.store.setActiveProfiles(profiles)
}

// ActiveProfiles returns the slice of active configuration profile names.
func (this *Config) ActiveProfiles() []string {
	this.ensureReady()
	return this.store.profiles
}

// GetConfigValue retrieves a string configuration value by dot-notated key path,
// applying registered overrides and converting the value to string.
func (this *Config) GetConfigValue(key string) (string, Error) {
	val, err := this.LookupConfigValue(key)
	if err != nil {
		if err.Name() == keyNotFoundErrorName || err.Name() == invalidTypeKeyErrorName {
			err.LogError()
		}
		return "", err
	}
	return val, nil
}

// LookupConfigValue retrieves a string configuration value by dot-notated key path,
// applying registered overrides and converting the value to string without logging errors.
func (this *Config) LookupConfigValue(key string) (string, Error) {
	this.ensureReady()
	segments, err := parsePath(key)
	if err != nil {
		return "", err
	}

	v, sliceIndices, err := this.store.resolveValueBySegments(segments, key)
	if err != nil {
		return "", err
	}

	if o, ok := this.overrides.resolveForSegments(segments, sliceIndices); ok {
		v = o
	}

	val, err := this.converter.convert(v, reflect.TypeFor[string]())
	if err != nil {
		return "", err
	}
	return val.String(), nil
}

// getSubConfigBySegments extracts an isolated sub-configuration for already-parsed path segments.
func (this *Config) getSubConfigBySegments(segments []string, fullKey string) (*Config, Error) {
	sliceIndices := map[int]int{}
	c, wrappedSlice, err := getMapValue(this.store.activeConfig().Map(), segments, fullKey, 0, sliceIndices)
	if err != nil {
		return this.newChildConfig(), err
	}
	s := this.newChildConfig()
	s.store.config = NewHashMapFor(deepCloneMap(c))
	s.store.result = NewHashMapFor(deepCloneMap(c))
	s.store.wrappedSlice = wrappedSlice
	stripCount := len(segments)
	if wrappedSlice {
		stripCount--
	}
	this.overrides.copyForSegments(s.overrides, segments, sliceIndices, stripCount)
	return s, nil
}

// IsWrappedSlice reports whether this Config was constructed by GetSubConfig wrapping
// a terminal sequence value rather than a map section.
func (this *Config) IsWrappedSlice() bool {
	this.ensureReady()
	return this.store.wrappedSlice
}

// GetSubConfig extracts and returns an isolated sub-configuration rooted at the specified
// dot-separated key path, deep-cloning backing maps and propagating matching prefix overrides.
func (this *Config) GetSubConfig(key string) (*Config, Error) {
	this.ensureReady()
	segments, err := parsePath(key)
	if err != nil {
		return this.newChildConfig(), err
	}
	return this.getSubConfigBySegments(segments, key)
}

// GetMapSubConfig extracts and returns an isolated sub-configuration rooted at the specified
// dot-separated key path, rejecting terminal sequence values with an InvalidTypeKeyError.
func (this *Config) GetMapSubConfig(key string) (*Config, Error) {
	this.ensureReady()
	segments, err := parsePath(key)
	if err != nil {
		return this.newChildConfig(), err
	}
	sub, err := this.getSubConfigBySegments(segments, key)
	if err != nil {
		return sub, err
	}
	if sub.store.wrappedSlice {
		return this.newChildConfig(), NewInvalidTypeKeyError(segments[len(segments)-1], key)
	}
	return sub, nil
}

// InitConfig executes configuration initialization:
// 1. Invokes discovered ConfigurationParser and KeyValueConfigurationParser instances per filesystem.
// 2. Merges default configurations, copies duplicated subtrees, and merges base configs.
// 3. Resolves active profiles and merges active profile configurations into the final result map.
//
// Returns an error if the container has already been initialized.
func (this *Config) InitConfig() Error {
	this.ensureReady()
	return this.store.initConfig(this.overrides, this.converter)
}

// Unmarshal maps active configuration values into the fields of the target struct pointer
// and validates the resulting structure using defined validation tags.
func (this *Config) Unmarshal(obj any) Error {
	this.ensureReady()
	return this.unmarshaler.unmarshal(obj)
}

// UnmarshalExported maps active configuration values into exported struct fields using
// `config` tag, `private` tag, or acronym-aware lowerCamelCase key resolution, without
// running struct validation. Unexported fields are skipped at every recursion depth.
func (this *Config) UnmarshalExported(obj any) Error {
	this.ensureReady()
	return this.unmarshaler.unmarshalExported(obj)
}

// ValidateExported validates an exported struct (or pointer to an exported struct) directly
// using the configured MessageSourceValidator and returns a localized ValidationError on failure.
func (this *Config) ValidateExported(obj any) Error {
	this.ensureReady()
	return this.validator.validateExported(obj)
}
