// Package config provides hierarchical application configuration loading,
// profile merging, overrides, type conversion, unmarshaling, and validation for Rays.
package config

import (
	"io/fs"
	"reflect"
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

// overrideRank captures the precedence of a single matched slice-index segment.
// Canonical "[N]" segments outrank aliases; among aliases, lexicographically smaller tokens win.
type overrideRank struct {
	token     string
	canonical bool
}

// overrideValue pairs a registered override value with the precedence ranks of any
// slice-index prefixes stripped while propagating into child configurations.
type overrideValue struct {
	value string
	ranks []overrideRank
}

// parsedSliceIndex holds the result of parsing a leading bracketed non-negative slice index token.
type parsedSliceIndex struct {
	token     string
	rest      string
	idx       int
	canonical bool
}

// sliceOverrideIndex stores pre-indexed exact whole-element and field-scoped overrides
// for a single slice field, preserving multi-level precedence metadata across canonical and alias spellings.
type sliceOverrideIndex struct {
	elements map[int]overrideValue
	fields   map[int]map[string]overrideValue
}

// Config manages hierarchical configuration data, profiles, defaults, overrides,
// and unmarshaling into strongly-typed structures.
type Config struct {
	logger          *logger.Logger
	validator       *validator.Validate
	config          HashMap[string, any]
	profileConfig   HashMap[string, HashMap[string, any]]
	overrides       HashMap[string, overrideValue]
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
		overrides:       NewHashMap[string, overrideValue](),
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
		overrides:       NewHashMap[string, overrideValue](),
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
	normalized := make([]string, len(segments))
	for i, seg := range segments {
		normalized[i] = this.normalizeOverrideSegment(seg)
	}
	this.overrides.Put(strings.Join(normalized, "."), overrideValue{value: value})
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

// nestConfigAt wraps config in nested maps along the parsed path segments of root.
func (this *Config) nestConfigAt(config map[string]any, root string) (map[string]any, Error) {
	elems, err := this.parsePath(root)
	if err != nil {
		return nil, err
	}
	for _, e := range slices.Backward(elems) {
		config = map[string]any{e: config}
	}
	return config, nil
}

// loadDefaultConfigAt merges default configuration values nested under a dot-delimited root key path.
func (this *Config) loadDefaultConfigAt(config map[string]any, root string) Error {
	nested, err := this.nestConfigAt(config, root)
	if err != nil {
		return err
	}
	this.loadDefaultConfig(nested)
	return nil
}

// LoadDefaultConfigAt merges default configuration values nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized or if root is not a valid path.
func (this *Config) LoadDefaultConfigAt(config map[string]any, root string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	return this.loadDefaultConfigAt(config, root)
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
func (this *Config) loadConfigAt(config map[string]any, root string) Error {
	nested, err := this.nestConfigAt(config, root)
	if err != nil {
		return err
	}
	this.loadConfig(nested)
	return nil
}

// LoadConfigAt merges configuration values nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized or if root is not a valid path.
func (this *Config) LoadConfigAt(config map[string]any, root string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	return this.loadConfigAt(config, root)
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
func (this *Config) loadConfigForProfileAt(config map[string]any, profile, root string) Error {
	nested, err := this.nestConfigAt(config, root)
	if err != nil {
		return err
	}
	this.loadConfigForProfile(nested, profile)
	return nil
}

// LoadConfigForProfileAt merges configuration values for a profile nested under a dot-delimited root key path.
// Returns an error if the container has already been initialized or if root is not a valid path.
func (this *Config) LoadConfigForProfileAt(config map[string]any, profile, root string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	return this.loadConfigForProfileAt(config, profile, root)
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
	segments, err := this.parsePath(key)
	if err != nil {
		return "", err
	}

	if len(segments) == 1 {
		return this.getConfigValueBySegment(segments[0], key)
	}
	parentSegments := segments[:len(segments)-1]
	c, wrappedSlice, err := this.getSubConfigBySegments(parentSegments, key)
	if err != nil {
		err.LogError()
		return "", err
	}

	lastSeg := segments[len(segments)-1]
	if wrappedSlice {
		return c.getSliceConfigValue(parentSegments[len(parentSegments)-1], lastSeg, key)
	}
	return c.getConfigValueBySegment(lastSeg, key)
}

// getSliceConfigValue resolves a final slice index segment against the wrapped slice fieldName,
// validating index bounds and applying the highest-precedence whole-element override.
func (this *Config) getSliceConfigValue(fieldName, indexSeg, fullKey string) (string, Error) {
	idx, err := strconv.Atoi(indexSeg)
	if err != nil {
		return "", NewInvalidTypeKeyError(fieldName, fullKey)
	}
	raw, _ := this.getActiveConfig().Get(fieldName).Get()
	vals, _ := raw.([]any)
	if idx < 0 || idx >= len(vals) {
		return "", NewKeyNotFoundError(indexSeg, fullKey)
	}
	v := vals[idx]
	sliceOverrides := this.buildSliceOverrideIndex(fieldName)
	if o, ok := sliceOverrides.elements[idx]; ok {
		v = o.value
	}
	val, convErr := this.convert(v, reflect.TypeFor[string]())
	if convErr != nil {
		return "", convErr
	}
	return val.String(), nil
}

// getConfigValueBySegment retrieves a single decoded key from the active config map,
// applying any registered override and converting the value to string.
func (this *Config) getConfigValueBySegment(segment, fullKey string) (string, Error) {
	override := this.normalizeOverrideSegment(segment)
	v, ok := this.getActiveConfig().Get(segment).Get()
	if !ok {
		this.logger.Debug("GetConfigValue: last key failed")
		return "", NewKeyNotFoundError(fullKey, segment)
	}
	if o, ok := this.overrides.Get(override).Get(); ok {
		v = o.value
	}
	val, err := this.convert(v, reflect.TypeFor[string]())
	if err != nil {
		return "", err
	}
	return val.String(), nil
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
// be non-empty. Empty segments, unclosed/nested brackets, or unexpected characters return an error.
func (this *Config) parsePath(path string) ([]string, Error) {
	if path == "" {
		return nil, NewKeyNotFoundError(path, path)
	}

	var segments []string
	i := 0
	for i < len(path) {
		if path[i] == '[' {
			end := strings.IndexByte(path[i+1:], ']')
			if end <= 0 {
				return nil, NewKeyNotFoundError(path, path)
			}
			inner := path[i+1 : i+1+end]
			if strings.ContainsRune(inner, '[') {
				return nil, NewKeyNotFoundError(path, path)
			}
			segments = append(segments, inner)
			i += end + 2
		} else {
			start := i
			for i < len(path) && this.isWordByte(path[i]) {
				i++
			}
			if i == start {
				return nil, NewKeyNotFoundError(path, path)
			}
			segments = append(segments, path[start:i])
		}

		if i < len(path) {
			if path[i] != '.' {
				return nil, NewKeyNotFoundError(path, path)
			}
			i++
			if i == len(path) {
				return nil, NewKeyNotFoundError(path, path)
			}
		}
	}

	return segments, nil
}

// getMapValue recursively traverses nested maps and slices in m along the decoded path segments,
// recording in sliceIndices the segment positions that traversed a slice and their parsed index.
// When the final segment resolves to a slice, it returns the slice wrapped under its field name
// and sets wrappedSlice to true.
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
		if idx, err := strconv.Atoi(keys[1]); err == nil {
			if idx < 0 || idx >= len(val) {
				return nil, false, NewKeyNotFoundError(keys[1], fullKey)
			}
			sliceIndices[offset+1] = idx
			// GetConfigValue needs this.
			return this.getMapValue(map[string]any{keys[1]: val[idx]}, keys[1:], fullKey, offset+1, sliceIndices)
		}
		return nil, false, NewInvalidTypeKeyError(k, fullKey)
	}
	return nil, false, NewInvalidTypeKeyError(k, fullKey)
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

// parseBracketedSliceIndex parses a leading bracketed non-negative integer index from rem
// (e.g. "[1]", "[+1]", "[01]"), returning the raw token, parsed index, remainder after "]",
// and whether the token used the exact canonical "[idx]" spelling.
func (this *Config) parseBracketedSliceIndex(rem string) (parsedSliceIndex, bool) {
	afterOpen, hasOpen := strings.CutPrefix(rem, "[")
	if !hasOpen {
		return parsedSliceIndex{}, false
	}
	token, rest, hasClose := strings.Cut(afterOpen, "]")
	parsed, err := strconv.Atoi(token)
	if !hasClose || err != nil || parsed < 0 {
		return parsedSliceIndex{}, false
	}
	return parsedSliceIndex{
		token:     token,
		rest:      rest,
		idx:       parsed,
		canonical: token == strconv.Itoa(parsed),
	}, true
}

// isHigherOverridePrecedence reports whether candidate outranks existing by comparing
// accumulated slice-index ranks from outermost to innermost: canonical "[N]" outranks
// aliases, and lexicographically smaller alias tokens win.
func (this *Config) isHigherOverridePrecedence(candidate, existing []overrideRank) bool {
	n := min(len(candidate), len(existing))
	better := false
	for i := range n {
		a, b := candidate[i], existing[i]
		if a.canonical != b.canonical {
			better = a.canonical
			break
		}
		if a.token != b.token {
			better = a.token < b.token
			break
		}
	}
	return better
}

// matchOverrideSegments checks whether overrideKey starts with the given path segments (followed by "."),
// comparing bracketed numeric index spellings numerically only at positions recorded in sliceIndices.
// It returns the remaining suffix, the ordered ranks of matched slice segments, and whether it matched.
func (this *Config) matchOverrideSegments(overrideKey string, segments []string, sliceIndices map[int]int) (string, []overrideRank, bool) {
	rem := overrideKey
	var matchedRanks []overrideRank
	for i, seg := range segments {
		if idx, isSlice := sliceIndices[i]; isSlice {
			parsed, matched := this.parseBracketedSliceIndex(rem)
			if !matched || parsed.idx != idx {
				return "", nil, false
			}
			rest, hasDot := strings.CutPrefix(parsed.rest, ".")
			if !hasDot {
				return "", nil, false
			}
			matchedRanks = append(matchedRanks, overrideRank{
				token:     parsed.token,
				canonical: parsed.canonical,
			})
			rem = rest
			continue
		}
		prefix := this.normalizeOverrideSegment(seg) + "."
		rest, hasPrefix := strings.CutPrefix(rem, prefix)
		if !hasPrefix {
			return "", nil, false
		}
		rem = rest
	}
	return rem, matchedRanks, true
}

// copyOverridesForSegments copies overrides matching segments into target, appending the
// precedence ranks of stripped slice prefixes and resolving collisions deterministically so
// complete and staged traversals always agree. When childPrefix is non-empty (e.g. for a
// wrapped slice child retaining its field name), it is prepended to each copied override key.
func (this *Config) copyOverridesForSegments(target *Config, segments []string, sliceIndices map[int]int, childPrefix string) {
	for k, ov := range this.overrides.Iterator() {
		rem, matchedRanks, ok := this.matchOverrideSegments(k, segments, sliceIndices)
		if !ok {
			continue
		}
		childKey := childPrefix + rem
		candidate := overrideValue{
			value: ov.value,
			ranks: slices.Concat(ov.ranks, matchedRanks),
		}
		if existing, exists := target.overrides.Get(childKey).Get(); !exists || this.isHigherOverridePrecedence(candidate.ranks, existing.ranks) {
			target.overrides.Put(childKey, candidate)
		}
	}
}

// recordSliceOverride stores a single parsed slice override into idx, preserving multi-level
// precedence ranks and keeping the highest-precedence override for each element or child key.
func (this *Config) recordSliceOverride(idx *sliceOverrideIndex, parsed parsedSliceIndex, ov overrideValue) {
	candidate := overrideValue{
		value: ov.value,
		ranks: append(slices.Clone(ov.ranks), overrideRank{
			token:     parsed.token,
			canonical: parsed.canonical,
		}),
	}
	if parsed.rest == "" {
		if existing, exists := idx.elements[parsed.idx]; !exists || this.isHigherOverridePrecedence(candidate.ranks, existing.ranks) {
			idx.elements[parsed.idx] = candidate
		}
		return
	}
	suffix := strings.TrimPrefix(parsed.rest, ".")
	fieldMap := idx.fields[parsed.idx]
	if fieldMap == nil {
		fieldMap = map[string]overrideValue{}
		idx.fields[parsed.idx] = fieldMap
	}
	if existing, exists := fieldMap[suffix]; !exists || this.isHigherOverridePrecedence(candidate.ranks, existing.ranks) {
		fieldMap[suffix] = candidate
	}
}

// buildSliceOverrideIndex scans this container's overrides once for slice field key and builds
// an element-indexed map of exact whole-element overrides and field-scoped overrides with
// unified multi-level precedence.
func (this *Config) buildSliceOverrideIndex(key string) *sliceOverrideIndex {
	idx := &sliceOverrideIndex{
		elements: map[int]overrideValue{},
		fields:   map[int]map[string]overrideValue{},
	}
	if this.overrides.Size() == 0 {
		return idx
	}
	prefix := this.normalizeOverrideSegment(key) + "."
	for k, ov := range this.overrides.Iterator() {
		rem, ok := strings.CutPrefix(k, prefix)
		if !ok {
			continue
		}
		parsed, ok := this.parseBracketedSliceIndex(rem)
		if !ok {
			continue
		}
		this.recordSliceOverride(idx, parsed, ov)
	}
	return idx
}

// applySliceIndexOverrides copies the pre-indexed field-scoped overrides for elemIdx into target,
// preserving their accumulated prefix precedence ranks for deeper nested traversals.
func (this *Config) applySliceIndexOverrides(target *Config, idx *sliceOverrideIndex, elemIdx int) {
	for k, ov := range idx.fields[elemIdx] {
		target.overrides.Put(k, ov)
	}
}

// normalizeOverrideSegment formats a single decoded key or raw map key into the canonical
// lowercase form used when registering and matching overrides. Literal brackets and signs in
// keys are preserved so map keys such as "1", "+1", "01", "east", and "[east]" stay distinct.
func (this *Config) normalizeOverrideSegment(segment string) string {
	lower := String(segment).ToLowerCase().String()
	if this.needsBracketedSegment(lower) {
		return "[" + lower + "]"
	}
	return lower
}

// needsBracketedSegment reports whether a segment must be bracket-quoted in override keys
// (numeric indices/keys or keys containing non-word characters such as hyphens, spaces, dots, or brackets).
func (this *Config) needsBracketedSegment(segment string) bool {
	if _, err := strconv.Atoi(segment); err == nil {
		return true
	}
	for i := range len(segment) {
		if !this.isWordByte(segment[i]) {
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

// getSubConfigBySegments extracts an isolated sub-configuration for already-parsed path segments,
// also reporting whether the returned sub-configuration wraps a slice under its field name.
func (this *Config) getSubConfigBySegments(segments []string, fullKey string) (*Config, bool, Error) {
	sliceIndices := map[int]int{}
	c, wrappedSlice, err := this.getMapValue(this.getActiveConfig().Map(), segments, fullKey, 0, sliceIndices)
	if err != nil {
		return this.newChildConfig(), false, err
	}
	s := this.newChildConfig()
	s.config = NewHashMapFor(this.deepCloneMap(c))
	s.result = NewHashMapFor(this.deepCloneMap(c))
	childPrefix := ""
	if wrappedSlice {
		childPrefix = this.normalizeOverrideSegment(segments[len(segments)-1]) + "."
	}
	this.copyOverridesForSegments(s, segments, sliceIndices, childPrefix)
	return s, wrappedSlice, nil
}

// GetSubConfig extracts and returns an isolated sub-configuration rooted at the specified
// dot-separated key path, deep-cloning backing maps and propagating matching prefix overrides.
func (this *Config) GetSubConfig(key string) (*Config, Error) {
	segments, err := this.parsePath(key)
	if err != nil {
		return this.newChildConfig(), err
	}
	s, _, err := this.getSubConfigBySegments(segments, key)
	return s, err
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
				RaiseErr(this.loadConfigAt(source.config.Map(), duplicate.to))
			} else {
				RaiseErr(this.loadConfigForProfileAt(source.config.Map(), duplicate.profile, duplicate.to))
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
