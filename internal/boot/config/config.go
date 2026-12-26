// Package config provides hierarchical application configuration loading,
// profile merging, overrides, type conversion, unmarshaling, and validation for Rays.
package config

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	. "github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/util"
)

const (
	activeProfilesRootKey    = "rays"
	activeProfilesSectionKey = "profiles"
	activeProfilesLeafKey    = "active"
	activeProfilesConfigPath = "rays.profiles.active"
)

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

// InvalidPathError represents an error when a configuration key path is syntactically malformed.
type InvalidPathError struct {
	*DefaultError
}

// NewInvalidPathError constructs an InvalidPathError for the given malformed key path.
func NewInvalidPathError(path string) *InvalidPathError {
	return &InvalidPathError{NewError("InvalidPathError", "Invalid configuration path", "path", path)}
}

// configDuplicator defines a configuration duplication rule from a source path to a destination path,
// optionally scoped to an active profile.
type configDuplicator struct {
	from    string
	to      string
	profile string
}

// sliceMatchRank records a single matched slice-index token along a traversed override prefix.
type sliceMatchRank struct {
	token     string
	canonical bool
}

// overrideValue stores a registered override value together with its lowercased path segments,
// inheritance scope depth (0 for local registrations, incremented on each child copy), and
// outer-to-inner slice match ranks accumulated while stripping parent path prefixes.
type overrideValue struct {
	value    string
	segments []string
	ranks    []sliceMatchRank
	scope    int
}

// sliceOverrideIndex stores pre-indexed exact whole-element and field-scoped overrides
// for a single slice field, resolved deterministically across canonical and alias spellings.
type sliceOverrideIndex struct {
	elements map[int]overrideValue
	fields   map[int]map[string]overrideValue
}

// Config manages hierarchical configuration data, profiles, defaults, overrides,
// and unmarshaling into strongly-typed structures.
type Config struct {
	validator          i18n.MessageSourceValidator
	logger             *logger.Logger
	config             HashMap[string, any]
	profileConfig      HashMap[string, HashMap[string, any]]
	overrides          map[string]overrideValue
	result             HashMap[string, any]
	defaultConfig      HashMap[string, any]
	profiles           []string
	defaultConfigFS    []fs.FS
	duplicators        []configDuplicator
	configFS           []fs.FS
	lock               sync.Mutex
	initLock           sync.Mutex
	validatorLock      sync.Mutex
	initialized        int32
	profilesFromConfig bool
	wrappedSlice       bool
}

// NewConfig initializes and returns an empty Config container with a default logger and validator.
func NewConfig() *Config {
	c := &Config{
		configFS:        []fs.FS{},
		config:          NewHashMap[string, any](),
		defaultConfigFS: []fs.FS{},
		defaultConfig:   NewHashMap[string, any](),
		duplicators:     []configDuplicator{},
		overrides:       map[string]overrideValue{},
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
		overrides:       map[string]overrideValue{},
		profileConfig:   NewHashMap[string, HashMap[string, any]](),
		profiles:        []string{},
		result:          NewHashMap[string, any](),
		logger:          this.logger,
		validator:       this.getValidator(),
	}
}

// SetLogger replaces the logger instance used by the configuration container if non-nil.
func (this *Config) SetLogger(l *logger.Logger) {
	if l != nil {
		this.logger = l
	}
}

// SetValidator replaces the MessageSourceValidator instance used by the configuration container if non-nil.
func (this *Config) SetValidator(v i18n.MessageSourceValidator) {
	if v != nil {
		this.validatorLock.Lock()
		defer this.validatorLock.Unlock()
		this.validator = v
	}
}

// Clear clears the cached merged configuration results and resets the initialization state,
// allowing the configuration container to be re-initialized. Profiles resolved from
// "rays.profiles.active" are cleared so they are re-evaluated on the next InitConfig,
// while profiles set explicitly via SetActiveProfiles are preserved.
func (this *Config) Clear() {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.result.Clear()
	if this.profilesFromConfig {
		this.profiles = []string{}
		this.profilesFromConfig = false
	}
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
	this.profilesFromConfig = false
	this.config.Clear()
	this.profileConfig.Clear()
	this.result.Clear()
	clear(this.overrides)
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
// Returns an error if the container has already been initialized or if key is not a valid path.
func (this *Config) AddOverride(key, value string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	segments, err := this.parsePath(key)
	if err != nil {
		return err
	}
	lowerSegments := this.lowerSegments(segments)
	this.overrides[this.encodeOverrideKey(lowerSegments)] = overrideValue{
		value:    value,
		segments: lowerSegments,
	}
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

// stripActiveProfiles returns a copy of config with "rays.profiles.active" removed
// (pruning any parent "profiles" or "rays" maps that become empty), or returns config
// unchanged when that path is not present.
func (this *Config) stripActiveProfiles(config map[string]any) map[string]any {
	raysMap, ok := config[activeProfilesRootKey].(map[string]any)
	if !ok {
		return config
	}
	profilesMap, ok := raysMap[activeProfilesSectionKey].(map[string]any)
	if !ok {
		return config
	}
	if _, ok := profilesMap[activeProfilesLeafKey]; !ok {
		return config
	}
	cleaned := this.deepCloneMap(config)
	cleanedRays := cleaned[activeProfilesRootKey].(map[string]any)
	cleanedProfiles := cleanedRays[activeProfilesSectionKey].(map[string]any)
	delete(cleanedProfiles, activeProfilesLeafKey)
	if len(cleanedProfiles) == 0 {
		delete(cleanedRays, activeProfilesSectionKey)
	}
	if len(cleanedRays) == 0 {
		delete(cleaned, activeProfilesRootKey)
	}
	return cleaned
}

// parseActiveProfiles splits a comma-separated active profile string into a deduplicated,
// trimmed list of non-empty profile names while preserving declaration order.
func (this *Config) parseActiveProfiles(raw string) []string {
	var profiles []string
	for p := range strings.SplitSeq(raw, ",") {
		p = strings.TrimSpace(p)
		if p != "" && !slices.Contains(profiles, p) {
			profiles = append(profiles, p)
		}
	}
	return profiles
}

// resolveActiveProfilesFromConfig resolves active profiles from an override for
// "rays.profiles.active" or, if no override is registered, from the base configuration map.
func (this *Config) resolveActiveProfilesFromConfig() []string {
	segments := []string{activeProfilesRootKey, activeProfilesSectionKey, activeProfilesLeafKey}
	var raw string
	if o, ok := this.resolveOverrideForSegments(segments, nil); ok {
		raw = o
	} else if v, _, err := this.resolveValueBySegments(segments, activeProfilesConfigPath); err == nil {
		if converted, convErr := this.convert(v, reflect.TypeFor[string]()); convErr == nil {
			raw = converted.String()
		}
	}
	return this.parseActiveProfiles(raw)
}

// loadDefaultConfig merges raw default configuration values into the default configuration map,
// stripping any "rays.profiles.active" entry.
func (this *Config) loadDefaultConfig(config map[string]any) {
	this.defaultConfig.Merge(NewHashMapFor(this.stripActiveProfiles(config)))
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
// Returns an error if the container has already been initialized or if from is not a valid path.
func (this *Config) CopyDefaultConfig(from, to string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	if _, err := this.parsePath(from); err != nil {
		return err
	}
	this.duplicators = append(this.duplicators, configDuplicator{
		from: from,
		to:   to,
	})
	return nil
}

// CopyDefaultConfigForProfile registers a duplication rule copying default configuration for a specific profile.
// Returns an error if the container has already been initialized or if from is not a valid path.
func (this *Config) CopyDefaultConfigForProfile(from, to, profile string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	if _, err := this.parsePath(from); err != nil {
		return err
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

// loadConfigForProfile merges configuration values under the specified profile name,
// stripping any "rays.profiles.active" entry.
func (this *Config) loadConfigForProfile(config map[string]any, profile string) {
	config = this.stripActiveProfiles(config)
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
	this.profilesFromConfig = false
	return nil
}

// ActiveProfiles returns the slice of active configuration profile names.
func (this *Config) ActiveProfiles() []string {
	return this.profiles
}

// GetConfigValue retrieves a string configuration value by dot-notated key path,
// applying registered overrides and converting the value to string.
func (this *Config) GetConfigValue(key string) (string, Error) {
	val, err := this.LookupConfigValue(key)
	if err != nil {
		if err.Name() == "KeyNotFoundError" || err.Name() == "InvalidTypeKeyError" {
			err.LogError()
		}
		return "", err
	}
	return val, nil
}

// LookupConfigValue retrieves a string configuration value by dot-notated key path,
// applying registered overrides and converting the value to string without logging errors.
func (this *Config) LookupConfigValue(key string) (string, Error) {
	segments, err := this.parsePath(key)
	if err != nil {
		return "", err
	}

	v, sliceIndices, err := this.resolveValueBySegments(segments, key)
	if err != nil {
		return "", err
	}

	if o, ok := this.resolveOverrideForSegments(segments, sliceIndices); ok {
		v = o
	}

	val, err := this.convert(v, reflect.TypeFor[string]())
	if err != nil {
		return "", err
	}
	return val.String(), nil
}

// resolveValueBySegments traverses active configuration maps and slices along segments,
// returning the resolved value and recording every segment position that indexed a slice.
func (this *Config) resolveValueBySegments(segments []string, fullKey string) (val any, sliceIndices map[int]int, err Error) {
	cur := any(this.getActiveConfig().Map())
	sliceIndices = map[int]int{}
	prevSeg := ""
	for i, seg := range segments {
		switch container := cur.(type) {
		case map[string]any:
			next, ok := container[seg]
			if !ok {
				return nil, nil, NewKeyNotFoundError(seg, fullKey)
			}
			cur = next
		case []any:
			idx, convErr := strconv.Atoi(seg)
			if convErr != nil {
				if errors.Is(convErr, strconv.ErrRange) {
					return nil, nil, NewKeyNotFoundError(seg, fullKey)
				}
				return nil, nil, NewInvalidTypeKeyError(seg, fullKey)
			}
			if idx < 0 || idx >= len(container) {
				return nil, nil, NewKeyNotFoundError(seg, fullKey)
			}
			sliceIndices[i] = idx
			cur = container[idx]
		default:
			return nil, nil, NewInvalidTypeKeyError(prevSeg, fullKey)
		}
		prevSeg = seg
	}
	return cur, sliceIndices, nil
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

// isWordByte reports whether b is an ASCII word character ([A-Za-z0-9_]).
func (this *Config) isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// parsePath parses and validates a dot-separated configuration path into decoded literal segments.
// Unbracketed segments must consist of ASCII word characters ([A-Za-z0-9_]+); bracketed segments
// ([...]) may contain any non-bracket characters (such as dots, hyphens, spaces, or signs) and must
// be non-empty. Empty segments, unclosed/nested brackets, or unexpected characters return an InvalidPathError.
func (this *Config) parsePath(path string) ([]string, Error) {
	if path == "" {
		return nil, NewInvalidPathError(path)
	}

	var segments []string
	i := 0
	for i < len(path) {
		if path[i] == '[' {
			end := strings.IndexByte(path[i+1:], ']')
			if end <= 0 {
				return nil, NewInvalidPathError(path)
			}
			inner := path[i+1 : i+1+end]
			if strings.ContainsRune(inner, '[') {
				return nil, NewInvalidPathError(path)
			}
			segments = append(segments, inner)
			i += end + 2
		} else {
			start := i
			for i < len(path) && this.isWordByte(path[i]) {
				i++
			}
			if i == start {
				return nil, NewInvalidPathError(path)
			}
			segments = append(segments, path[start:i])
		}

		if i < len(path) {
			if path[i] != '.' {
				return nil, NewInvalidPathError(path)
			}
			i++
			if i == len(path) {
				return nil, NewInvalidPathError(path)
			}
		}
	}

	return segments, nil
}

// getMapValue recursively traverses nested maps and slices in m along the decoded path segments,
// recording in sliceIndices the segment positions that traversed a slice and their parsed index.
// wrappedSlice reports whether the returned map wraps a terminal slice under its own field name.
func (this *Config) getMapValue(m map[string]any, keys []string, fullKey string, offset int, sliceIndices map[int]int) (result map[string]any, wrappedSlice bool, err Error) {
	k := keys[0]
	v, ok := m[k]
	if !ok {
		return nil, false, NewKeyNotFoundError(k, fullKey)
	}
	if val, ok := v.(map[string]any); ok {
		if len(keys) > 1 {
			return this.getMapValue(val, keys[1:], fullKey, offset+1, sliceIndices)
		}
		return val, false, nil
	}
	if val, ok := v.([]any); ok {
		if len(keys) == 1 {
			// Unmarshal will always show the last key
			return map[string]any{k: val}, true, nil
		}
		idx, convErr := strconv.Atoi(keys[1])
		if convErr != nil {
			if errors.Is(convErr, strconv.ErrRange) {
				return nil, false, NewKeyNotFoundError(keys[1], fullKey)
			}
			return nil, false, NewInvalidTypeKeyError(k, fullKey)
		}
		if idx < 0 || idx >= len(val) {
			return nil, false, NewKeyNotFoundError(keys[1], fullKey)
		}
		sliceIndices[offset+1] = idx
		// GetConfigValue needs this.
		return this.getMapValue(map[string]any{keys[1]: val[idx]}, keys[1:], fullKey, offset+1, sliceIndices)
	}
	return nil, false, NewInvalidTypeKeyError(k, fullKey)
}

// lowerSegments returns a lowercased copy of segments.
func (this *Config) lowerSegments(segments []string) []string {
	lower := make([]string, len(segments))
	for i, seg := range segments {
		lower[i] = strings.ToLower(seg)
	}
	return lower
}

// encodeOverrideSegment encodes a single raw key or decoded path segment into a collision-free
// lowercase override map key using length-prefixed framing.
func (this *Config) encodeOverrideSegment(segment string) string {
	lower := strings.ToLower(segment)
	return strconv.Itoa(len(lower)) + ":" + lower
}

// encodeOverrideKey encodes lowercased or raw path segments into a collision-free override map key
// so a single literal map key can never collide with a multi-segment path.
func (this *Config) encodeOverrideKey(segments []string) string {
	parts := make([]string, len(segments))
	for i, seg := range segments {
		parts[i] = this.encodeOverrideSegment(seg)
	}
	return strings.Join(parts, ".")
}

// copyOverridesWithPrefix copies overrides whose leading segment matches key from this container
// into target, stripping that leading segment and incrementing inheritance scope depth.
func (this *Config) copyOverridesWithPrefix(target *Config, key string) {
	lowerKey := strings.ToLower(key)
	for _, ov := range this.overrides {
		if len(ov.segments) <= 1 || ov.segments[0] != lowerKey {
			continue
		}
		remSegs := ov.segments[1:]
		target.overrides[this.encodeOverrideKey(remSegs)] = overrideValue{
			value:    ov.value,
			segments: remSegs,
			ranks:    ov.ranks,
			scope:    ov.scope + 1,
		}
	}
}

// isHigherPriority reports whether cand outranks existing under the unified override precedence:
// closer registration scope wins first (child-local overrides outrank ancestor overrides even across
// map boundaries); within the same scope, earlier slice levels are compared outer-to-inner with
// canonical "N" beating aliases and lexicographically smaller alias tokens winning among aliases.
func (this *Config) isHigherPriority(cand, existing *overrideValue) bool {
	if cand.scope != existing.scope {
		return cand.scope < existing.scope
	}
	return slices.CompareFunc(cand.ranks, existing.ranks, func(a, b sliceMatchRank) int {
		if a.canonical != b.canonical {
			if a.canonical {
				return -1
			}
			return 1
		}
		return strings.Compare(a.token, b.token)
	}) < 0
}

// parseSliceIndexSegment parses a decoded non-negative integer slice index segment
// (e.g. "1", "+1", "01"), returning the parsed index, its match rank, and whether it is valid.
func (this *Config) parseSliceIndexSegment(seg string) (idx int, rank sliceMatchRank, ok bool) {
	parsed, err := strconv.Atoi(seg)
	if err != nil || parsed < 0 {
		return 0, sliceMatchRank{}, false
	}
	return parsed, sliceMatchRank{
		token:     seg,
		canonical: seg == strconv.Itoa(parsed),
	}, true
}

// matchOverridePrefix matches the first len(lowerSegments) elements of ovSegments against
// lowerSegments, comparing slice index positions numerically when present in sliceIndices.
func (this *Config) matchOverridePrefix(ovSegments, lowerSegments []string, sliceIndices map[int]int) ([]sliceMatchRank, bool) {
	var ranks []sliceMatchRank
	for i, seg := range lowerSegments {
		if idx, isSlice := sliceIndices[i]; isSlice {
			parsedIdx, rank, ok := this.parseSliceIndexSegment(ovSegments[i])
			if !ok || parsedIdx != idx {
				return nil, false
			}
			ranks = append(ranks, rank)
			continue
		}
		if ovSegments[i] != seg {
			return nil, false
		}
	}
	return ranks, true
}

// resolveOverrideForSegments resolves the highest-priority exact override matching segments,
// using direct lookup when no slice indices were traversed and unified scope/rank precedence otherwise.
func (this *Config) resolveOverrideForSegments(segments []string, sliceIndices map[int]int) (string, bool) {
	if len(this.overrides) == 0 {
		return "", false
	}
	if len(sliceIndices) == 0 {
		if ov, ok := this.overrides[this.encodeOverrideKey(segments)]; ok {
			return ov.value, true
		}
		return "", false
	}
	lowerSegments := this.lowerSegments(segments)
	var best overrideValue
	found := false
	for _, ov := range this.overrides {
		if len(ov.segments) != len(lowerSegments) {
			continue
		}
		matchedRanks, ok := this.matchOverridePrefix(ov.segments, lowerSegments, sliceIndices)
		if !ok {
			continue
		}
		candidate := overrideValue{
			value: ov.value,
			ranks: slices.Concat(ov.ranks, matchedRanks),
			scope: ov.scope,
		}
		if !found || this.isHigherPriority(&candidate, &best) {
			best = candidate
			found = true
		}
	}
	return best.value, found
}

// copyOverridesForSegments copies overrides matching segments into target, stripping stripCount leading
// segments, incrementing inheritance scope depth, and accumulating outer-to-inner slice match ranks so
// staged traversals resolve the exact same precedence as complete paths.
func (this *Config) copyOverridesForSegments(target *Config, segments []string, sliceIndices map[int]int, stripCount int) {
	lowerSegments := this.lowerSegments(segments)
	for _, ov := range this.overrides {
		if len(ov.segments) <= stripCount {
			continue
		}
		matchedRanks, ok := this.matchOverridePrefix(ov.segments, lowerSegments, sliceIndices)
		if !ok {
			continue
		}
		remSegs := ov.segments[stripCount:]
		if stripCount < len(lowerSegments) {
			remSegs = slices.Concat([]string{lowerSegments[stripCount]}, ov.segments[len(lowerSegments):])
		}
		remKey := this.encodeOverrideKey(remSegs)
		candidate := overrideValue{
			value:    ov.value,
			segments: remSegs,
			ranks:    slices.Concat(ov.ranks, matchedRanks),
			scope:    ov.scope + 1,
		}
		if existing, exists := target.overrides[remKey]; !exists || this.isHigherPriority(&candidate, &existing) {
			target.overrides[remKey] = candidate
		}
	}
}

// recordSliceOverride stores a single matched slice override into idx, appending its slice match rank
// to any inherited outer ranks and resolving conflicts with the unified scope and outer-to-inner precedence.
func (this *Config) recordSliceOverride(idx *sliceOverrideIndex, elemIdx int, rank sliceMatchRank, ov *overrideValue) {
	remSegs := ov.segments[2:]
	candidate := overrideValue{
		value:    ov.value,
		segments: remSegs,
		ranks:    slices.Concat(ov.ranks, []sliceMatchRank{rank}),
		scope:    ov.scope,
	}
	if len(remSegs) == 0 {
		if existing, exists := idx.elements[elemIdx]; !exists || this.isHigherPriority(&candidate, &existing) {
			idx.elements[elemIdx] = candidate
		}
		return
	}
	suffixKey := this.encodeOverrideKey(remSegs)
	fieldMap := idx.fields[elemIdx]
	if fieldMap == nil {
		fieldMap = map[string]overrideValue{}
		idx.fields[elemIdx] = fieldMap
	}
	if existing, exists := fieldMap[suffixKey]; !exists || this.isHigherPriority(&candidate, &existing) {
		fieldMap[suffixKey] = candidate
	}
}

// buildSliceOverrideIndex scans this container's overrides once for slice field key and builds
// an element-indexed map of exact whole-element overrides and field-scoped overrides using the
// unified scope and outer-to-inner override precedence.
func (this *Config) buildSliceOverrideIndex(key string) *sliceOverrideIndex {
	idx := &sliceOverrideIndex{
		elements: map[int]overrideValue{},
		fields:   map[int]map[string]overrideValue{},
	}
	if len(this.overrides) == 0 {
		return idx
	}
	lowerKey := strings.ToLower(key)
	for _, ov := range this.overrides {
		if len(ov.segments) < 2 || ov.segments[0] != lowerKey {
			continue
		}
		elemIdx, rank, ok := this.parseSliceIndexSegment(ov.segments[1])
		if !ok {
			continue
		}
		this.recordSliceOverride(idx, elemIdx, rank, &ov)
	}
	return idx
}

// applySliceIndexOverrides copies the pre-indexed field-scoped overrides for elemIdx into target,
// incrementing their inheritance scope depth.
func (this *Config) applySliceIndexOverrides(target *Config, idx *sliceOverrideIndex, elemIdx int) {
	for k, v := range idx.fields[elemIdx] {
		v.scope++
		target.overrides[k] = v
	}
}

// newSubConfigFromMap creates an isolated child Config from a literal map entry,
// deep-cloning its backing map and propagating overrides scoped to key.
func (this *Config) newSubConfigFromMap(key string, m map[string]any) *Config {
	s := this.newChildConfig()
	s.config = NewHashMapFor(this.deepCloneMap(m))
	s.result = NewHashMapFor(this.deepCloneMap(m))
	this.copyOverridesWithPrefix(s, key)
	return s
}

// getSubConfigBySegments extracts an isolated sub-configuration for already-parsed path segments.
func (this *Config) getSubConfigBySegments(segments []string, fullKey string) (*Config, Error) {
	sliceIndices := map[int]int{}
	c, wrappedSlice, err := this.getMapValue(this.getActiveConfig().Map(), segments, fullKey, 0, sliceIndices)
	if err != nil {
		return this.newChildConfig(), err
	}
	s := this.newChildConfig()
	s.config = NewHashMapFor(this.deepCloneMap(c))
	s.result = NewHashMapFor(this.deepCloneMap(c))
	s.wrappedSlice = wrappedSlice
	stripCount := len(segments)
	if wrappedSlice {
		stripCount--
	}
	this.copyOverridesForSegments(s, segments, sliceIndices, stripCount)
	return s, nil
}

// IsWrappedSlice reports whether this Config was constructed by GetSubConfig wrapping
// a terminal sequence value rather than a map section.
func (this *Config) IsWrappedSlice() bool {
	return this.wrappedSlice
}

// GetSubConfig extracts and returns an isolated sub-configuration rooted at the specified
// dot-separated key path, deep-cloning backing maps and propagating matching prefix overrides.
func (this *Config) GetSubConfig(key string) (*Config, Error) {
	segments, err := this.parsePath(key)
	if err != nil {
		return this.newChildConfig(), err
	}
	return this.getSubConfigBySegments(segments, key)
}

// GetMapSubConfig extracts and returns an isolated sub-configuration rooted at the specified
// dot-separated key path, rejecting terminal sequence values with an InvalidTypeKeyError.
func (this *Config) GetMapSubConfig(key string) (*Config, Error) {
	segments, err := this.parsePath(key)
	if err != nil {
		return this.newChildConfig(), err
	}
	sub, err := this.getSubConfigBySegments(segments, key)
	if err != nil {
		return sub, err
	}
	if sub.wrappedSlice {
		return this.newChildConfig(), NewInvalidTypeKeyError(segments[len(segments)-1], key)
	}
	return sub, nil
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
	configLoaders := DefaultTypeCache.FindTypesImplementing[ConfigurationParser]()
	defaultFSConfig := NewHashMap[string, any]()
	for _, l := range configLoaders {
		if loader, ok := reflect.New(l.Elem()).Interface().(ConfigurationParser); ok {
			for _, f := range this.defaultConfigFS {
				if err := loader.ParseConfigurationFilesystem(f, func(m map[string]any, profile string) {
					if profile == "" {
						defaultFSConfig.Merge(NewHashMapFor(this.stripActiveProfiles(m)))
					}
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
	config.Merge(defaultFSConfig)
	config.Merge(NewHashMapFor(this.deepCloneMap(this.defaultConfig.Map())))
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
	if len(this.profiles) == 0 {
		if activeProfiles := this.resolveActiveProfilesFromConfig(); len(activeProfiles) > 0 {
			this.profiles = activeProfiles
			this.profilesFromConfig = true
			this.logger.Debug("Config::Activating profiles from rays.profiles.active", "profiles", activeProfiles)
		}
	}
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
