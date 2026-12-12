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

// overrideEntry stores a registered override by its exact lowercased path segments,
// its string value, any slice-index precedence ranks accumulated from stripped prefixes,
// and its inheritance scope depth (0 for local overrides, incremented on each child copy).
type overrideEntry struct {
	value    string
	segments []string
	ranks    []overrideRank
	scope    int
}

// sliceOverrideIndex stores pre-indexed exact whole-element and field-scoped overrides
// for a single slice field, preserving multi-level precedence metadata across canonical and alias spellings.
type sliceOverrideIndex struct {
	elements map[int]overrideEntry
	fields   map[int]map[string]overrideEntry
}

// cloneVisitKey uniquely identifies an active mutable container (map or non-empty slice)
// during recursive deep cloning to break reference cycles safely.
type cloneVisitKey struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}

// Config manages hierarchical configuration data, profiles, defaults, overrides,
// and unmarshaling into strongly-typed structures.
type Config struct {
	logger          *logger.Logger
	validator       *validator.Validate
	config          HashMap[string, any]
	profileConfig   HashMap[string, HashMap[string, any]]
	result          HashMap[string, any]
	defaultConfig   HashMap[string, any]
	overrideIndex   map[string]int
	overrides       []overrideEntry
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
		overrideIndex:   map[string]int{},
		overrides:       []overrideEntry{},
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
		overrideIndex:   map[string]int{},
		overrides:       []overrideEntry{},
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

// getActiveValue looks up key in the active configuration without cloning the root map,
// distinguishing an explicitly present nil value (nil, true) from an absent key (nil, false).
func (this *Config) getActiveValue(key string) (any, bool) {
	active := this.getActiveConfig()
	if !active.ContainsKey(key) {
		return nil, false
	}
	v, _ := active.Get(key).Get()
	return v, true
}

// Reset clears all configurations, profiles, overrides, registered filesystems, and cached state.
func (this *Config) Reset() {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.profiles = []string{}
	this.config.Clear()
	this.result.Clear()
	this.overrides = []overrideEntry{}
	clear(this.overrideIndex)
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
	lowered := make([]string, len(segments))
	for i, seg := range segments {
		lowered[i] = String(seg).ToLowerCase().String()
	}
	this.upsertOverride(overrideEntry{
		value:    value,
		segments: lowered,
	})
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
// Returns an error if the container has already been initialized or if from or to is not a valid path.
func (this *Config) CopyDefaultConfig(from, to string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	if _, err := this.parsePath(from); err != nil {
		return err
	}
	if _, err := this.parsePath(to); err != nil {
		return err
	}
	this.duplicators = append(this.duplicators, configDuplicator{
		from: from,
		to:   to,
	})
	return nil
}

// CopyDefaultConfigForProfile registers a duplication rule copying default configuration for a specific profile.
// Returns an error if the container has already been initialized or if from or to is not a valid path.
func (this *Config) CopyDefaultConfigForProfile(from, to, profile string) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}
	if _, err := this.parsePath(from); err != nil {
		return err
	}
	if _, err := this.parsePath(to); err != nil {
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
// applying registered overrides and converting the value to string without cloning backing containers.
func (this *Config) GetConfigValue(key string) (string, Error) {
	segments, err := this.parsePath(key)
	if err != nil {
		return "", err
	}

	firstVal, ok := this.getActiveValue(segments[0])
	if !ok {
		err := NewKeyNotFoundError(key, segments[0])
		if len(segments) > 1 {
			err.LogError()
		} else {
			this.logger.Debug("GetConfigValue: last key failed")
		}
		return "", err
	}

	sliceIndices := map[int]int{}
	v := firstVal
	if len(segments) > 1 {
		v, err = this.resolveChildValue(firstVal, segments, key, 0, sliceIndices)
		if err != nil {
			err.LogError()
			return "", err
		}
	}
	if o, ok := this.findOverrideForSegments(segments, sliceIndices); ok {
		v = o
	}
	val, err := this.convert(v, reflect.TypeFor[string]())
	if err != nil {
		return "", err
	}
	return val.String(), nil
}

// resolveChildValue traverses nested maps (including typed string-keyed maps) and slices
// (including typed slices) starting from the already-looked-up value at segments[0] (at position offset),
// validating slice bounds without copying containers.
func (this *Config) resolveChildValue(current any, segments []string, fullKey string, offset int, sliceIndices map[int]int) (any, Error) {
	if childMap, ok := current.(map[string]any); ok {
		nextKey := segments[1]
		nextVal, exists := childMap[nextKey]
		if !exists {
			return nil, NewKeyNotFoundError(fullKey, nextKey)
		}
		if len(segments) == 2 {
			return nextVal, nil
		}
		return this.resolveChildValue(nextVal, segments[1:], fullKey, offset+1, sliceIndices)
	}
	if current != nil {
		rv := reflect.ValueOf(current)
		if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
			nextKey := segments[1]
			elemVal := rv.MapIndex(reflect.ValueOf(nextKey).Convert(rv.Type().Key()))
			if !elemVal.IsValid() {
				return nil, NewKeyNotFoundError(fullKey, nextKey)
			}
			nextVal := elemVal.Interface()
			if len(segments) == 2 {
				return nextVal, nil
			}
			return this.resolveChildValue(nextVal, segments[1:], fullKey, offset+1, sliceIndices)
		}
		if rv.Kind() == reflect.Slice {
			idx, err := strconv.Atoi(segments[1])
			if err != nil {
				return nil, NewInvalidTypeKeyError(segments[0], fullKey)
			}
			if idx < 0 || idx >= rv.Len() {
				return nil, NewKeyNotFoundError(segments[1], fullKey)
			}
			sliceIndices[offset+1] = idx
			elem := rv.Index(idx).Interface()
			if len(segments) == 2 {
				return elem, nil
			}
			return this.resolveChildValue(elem, segments[1:], fullKey, offset+1, sliceIndices)
		}
	}
	return nil, NewInvalidTypeKeyError(segments[0], fullKey)
}

// deepCloneMap returns an independent deep copy of the provided string-to-any map,
// cloning any nested maps or slices recursively while memoizing clones within one operation.
func (this *Config) deepCloneMap(m map[string]any) map[string]any {
	return this.deepCloneMapVisited(m, map[cloneVisitKey]any{})
}

// deepCloneMapVisited recursively clones m while memoizing visited containers to break cycles
// and avoid exponential re-cloning on shared subgraphs.
func (this *Config) deepCloneMapVisited(m map[string]any, visited map[cloneVisitKey]any) map[string]any {
	if m == nil {
		return nil
	}
	key := cloneVisitKey{typ: reflect.TypeOf(m), ptr: reflect.ValueOf(m).Pointer()}
	if existing, ok := visited[key].(map[string]any); ok {
		return existing
	}
	cp := make(map[string]any, len(m))
	visited[key] = cp
	for k, v := range m {
		cp[k] = this.deepCloneValueVisited(v, visited)
	}
	return cp
}

// deepCloneSlice returns an independent deep copy of the provided slice,
// cloning any nested maps or slices recursively while memoizing clones within one operation.
func (this *Config) deepCloneSlice(s []any) []any {
	return this.deepCloneSliceVisited(s, map[cloneVisitKey]any{})
}

// deepCloneSliceVisited recursively clones s while memoizing visited containers to break cycles
// and avoid exponential re-cloning on shared subgraphs.
func (this *Config) deepCloneSliceVisited(s []any, visited map[cloneVisitKey]any) []any {
	if s == nil {
		return nil
	}
	if len(s) == 0 {
		return []any{}
	}
	key := cloneVisitKey{typ: reflect.TypeOf(s), ptr: reflect.ValueOf(s).Pointer(), length: len(s)}
	if existing, ok := visited[key].([]any); ok {
		return existing
	}
	cp := make([]any, len(s))
	visited[key] = cp
	for i, v := range s {
		cp[i] = this.deepCloneValueVisited(v, visited)
	}
	return cp
}

// deepCloneTypedSliceVisited returns an independent copy of a typed Go slice while preserving
// its concrete slice type, recursively cloning nested mutable values, and memoizing visited slices.
func (this *Config) deepCloneTypedSliceVisited(rv reflect.Value, visited map[cloneVisitKey]any) any {
	if rv.IsNil() {
		return rv.Interface()
	}
	if rv.Len() == 0 {
		return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
	}
	key := cloneVisitKey{typ: rv.Type(), ptr: rv.Pointer(), length: rv.Len()}
	if existing, ok := visited[key]; ok {
		return existing
	}
	cp := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
	visited[key] = cp.Interface()
	for i := range rv.Len() {
		if cloned := this.deepCloneValueVisited(rv.Index(i).Interface(), visited); cloned != nil {
			cp.Index(i).Set(reflect.ValueOf(cloned))
		}
	}
	return cp.Interface()
}

// deepCloneTypedMapVisited returns an independent copy of a typed Go map while preserving
// its concrete map type, recursively cloning nested mutable values, and memoizing visited maps.
func (this *Config) deepCloneTypedMapVisited(rv reflect.Value, visited map[cloneVisitKey]any) any {
	if rv.IsNil() {
		return rv.Interface()
	}
	key := cloneVisitKey{typ: rv.Type(), ptr: rv.Pointer()}
	if existing, ok := visited[key]; ok {
		return existing
	}
	cp := reflect.MakeMapWithSize(rv.Type(), rv.Len())
	visited[key] = cp.Interface()
	iter := rv.MapRange()
	for iter.Next() {
		clonedVal := this.deepCloneValueVisited(iter.Value().Interface(), visited)
		var valRV reflect.Value
		if clonedVal != nil {
			valRV = reflect.ValueOf(clonedVal)
		} else {
			valRV = reflect.Zero(rv.Type().Elem())
		}
		cp.SetMapIndex(iter.Key(), valRV)
	}
	return cp.Interface()
}

// deepCloneValueVisited returns a deep copy of v if v is a map or slice (preserving concrete types),
// or returns v unaltered if it is an immutable scalar type.
func (this *Config) deepCloneValueVisited(v any, visited map[cloneVisitKey]any) any {
	switch val := v.(type) {
	case map[string]any:
		return this.deepCloneMapVisited(val, visited)
	case []any:
		return this.deepCloneSliceVisited(val, visited)
	default:
		if v != nil {
			rv := reflect.ValueOf(v)
			if rv.Kind() == reflect.Slice {
				return this.deepCloneTypedSliceVisited(rv, visited)
			}
			if rv.Kind() == reflect.Map {
				return this.deepCloneTypedMapVisited(rv, visited)
			}
		}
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
	if v != nil {
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice {
			if len(keys) == 1 {
				// Unmarshal will always show the last key
				return map[string]any{k: v}, true, nil
			}
			if idx, err := strconv.Atoi(keys[1]); err == nil {
				if idx < 0 || idx >= rv.Len() {
					return nil, false, NewKeyNotFoundError(keys[1], fullKey)
				}
				sliceIndices[offset+1] = idx
				// GetConfigValue needs this.
				return this.getMapValue(map[string]any{keys[1]: rv.Index(idx).Interface()}, keys[1:], fullKey, offset+1, sliceIndices)
			}
			return nil, false, NewInvalidTypeKeyError(k, fullKey)
		}
	}
	return nil, false, NewInvalidTypeKeyError(k, fullKey)
}

// encodeOverrideSegments encodes an exact sequence of lowercased path segments into a
// collision-free length-prefixed index key so distinct segment sequences never collide.
func (this *Config) encodeOverrideSegments(segments []string) string {
	parts := make([]string, len(segments))
	for i, seg := range segments {
		parts[i] = strconv.Itoa(len(seg)) + ":" + seg + ";"
	}
	return strings.Join(parts, "")
}

// upsertOverride inserts or replaces an override entry matching the exact segment sequence
// in O(1) time via overrideIndex, keeping the higher-precedence entry or replacing on
// same-scope re-registration without accumulated slice ranks.
func (this *Config) upsertOverride(candidate overrideEntry) {
	encoded := this.encodeOverrideSegments(candidate.segments)
	if pos, exists := this.overrideIndex[encoded]; exists {
		existing := this.overrides[pos]
		if (candidate.scope == existing.scope && len(candidate.ranks) == 0 && len(existing.ranks) == 0) ||
			this.isHigherOverridePrecedence(candidate, existing) {
			this.overrides[pos] = candidate
		}
		return
	}
	this.overrideIndex[encoded] = len(this.overrides)
	this.overrides = append(this.overrides, candidate)
}

// getSegmentOverride looks up an exact single-segment override in O(1) time by literal key
// identity (case-insensitive) without joining segments into a string.
func (this *Config) getSegmentOverride(key string) (string, bool) {
	if len(this.overrides) == 0 {
		return "", false
	}
	lower := String(key).ToLowerCase().String()
	encoded := strconv.Itoa(len(lower)) + ":" + lower + ";"
	pos, exists := this.overrideIndex[encoded]
	if !exists {
		return "", false
	}
	return this.overrides[pos].value, true
}

// copyOverridesForKey copies child overrides whose first segment matches key (case-insensitive)
// into target, stripping only that first segment while incrementing inheritance scope and preserving ranks.
func (this *Config) copyOverridesForKey(target *Config, key string) {
	if len(this.overrides) == 0 {
		return
	}
	lower := String(key).ToLowerCase().String()
	for i := range this.overrides {
		entry := this.overrides[i]
		if len(entry.segments) > 1 && entry.segments[0] == lower {
			target.upsertOverride(overrideEntry{
				value:    entry.value,
				segments: entry.segments[1:],
				ranks:    entry.ranks,
				scope:    entry.scope + 1,
			})
		}
	}
}

// isHigherOverridePrecedence defines a strict total order over override entries, making
// precedence independent of registration order: closer-scoped overrides (smaller scope depth)
// outrank inherited ancestor overrides across both map and slice boundaries; within the same
// scope depth, slice ranks are compared outermost to innermost with canonical "[N]" outranking
// aliases and lexicographically smaller alias tokens winning.
func (this *Config) isHigherOverridePrecedence(candidate, existing overrideEntry) bool {
	if candidate.scope != existing.scope {
		return candidate.scope < existing.scope
	}
	better := false
	for i := range min(len(candidate.ranks), len(existing.ranks)) {
		a, b := candidate.ranks[i], existing.ranks[i]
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

// matchOverridePath checks whether entrySegments starts with querySegments, comparing
// numeric index spellings only at positions recorded in sliceIndices and comparing all
// other segments by exact lowercased identity.
func (this *Config) matchOverridePath(entrySegments, querySegments []string, sliceIndices map[int]int) ([]string, []overrideRank, bool) {
	if len(entrySegments) < len(querySegments) {
		return nil, nil, false
	}
	var matchedRanks []overrideRank
	for i, seg := range querySegments {
		entrySeg := entrySegments[i]
		if idx, isSlice := sliceIndices[i]; isSlice {
			parsed, err := strconv.Atoi(entrySeg)
			if err != nil || parsed != idx {
				return nil, nil, false
			}
			matchedRanks = append(matchedRanks, overrideRank{
				token:     entrySeg,
				canonical: entrySeg == strconv.Itoa(idx),
			})
			continue
		}
		if entrySeg != String(seg).ToLowerCase().String() {
			return nil, nil, false
		}
	}
	return entrySegments[len(querySegments):], matchedRanks, true
}

// findOverrideForSegments finds the highest-precedence exact override matching segments
// with slice traversal positions recorded in sliceIndices. When no slice indices were
// traversed, it probes overrideIndex directly in O(1) time.
func (this *Config) findOverrideForSegments(segments []string, sliceIndices map[int]int) (string, bool) {
	if len(this.overrides) == 0 {
		return "", false
	}
	if len(sliceIndices) == 0 {
		lowered := make([]string, len(segments))
		for i, seg := range segments {
			lowered[i] = String(seg).ToLowerCase().String()
		}
		pos, exists := this.overrideIndex[this.encodeOverrideSegments(lowered)]
		if !exists {
			return "", false
		}
		return this.overrides[pos].value, true
	}
	var best overrideEntry
	found := false
	for i := range this.overrides {
		entry := this.overrides[i]
		rem, matchedRanks, ok := this.matchOverridePath(entry.segments, segments, sliceIndices)
		if !ok || len(rem) != 0 {
			continue
		}
		candidate := overrideEntry{
			value: entry.value,
			ranks: slices.Concat(entry.ranks, matchedRanks),
			scope: entry.scope,
		}
		if !found || this.isHigherOverridePrecedence(candidate, best) {
			best = candidate
			found = true
		}
	}
	return best.value, found
}

// copyOverridesForSegments copies overrides matching segments into target, incrementing scope
// depth, appending the precedence ranks of stripped slice prefixes, and resolving collisions
// deterministically so complete and staged traversals always agree. When retainedSegment is
// non-empty (for a wrapped slice child retaining its field name), exact matches are preserved
// under retainedSegment as well as child overrides; otherwise exact matches with no remaining
// path are discarded.
func (this *Config) copyOverridesForSegments(target *Config, segments []string, sliceIndices map[int]int, retainedSegment string) {
	for i := range this.overrides {
		entry := this.overrides[i]
		rem, matchedRanks, ok := this.matchOverridePath(entry.segments, segments, sliceIndices)
		if !ok {
			continue
		}
		if len(rem) == 0 && retainedSegment == "" {
			continue
		}
		childSegs := rem
		if retainedSegment != "" {
			childSegs = slices.Concat([]string{retainedSegment}, rem)
		}
		target.upsertOverride(overrideEntry{
			value:    entry.value,
			segments: childSegs,
			ranks:    slices.Concat(entry.ranks, matchedRanks),
			scope:    entry.scope + 1,
		})
	}
}

// indexSliceOverrideEntry parses idxSeg as a non-negative slice index and stores the resulting
// whole-element or field-scoped override in idx, keeping the highest-precedence entry per key.
func (this *Config) indexSliceOverrideEntry(idx *sliceOverrideIndex, idxSeg string, restSegs []string, entry overrideEntry) {
	parsed, err := strconv.Atoi(idxSeg)
	if err != nil || parsed < 0 {
		return
	}
	candidate := overrideEntry{
		value:    entry.value,
		segments: restSegs,
		ranks: append(slices.Clone(entry.ranks), overrideRank{
			token:     idxSeg,
			canonical: idxSeg == strconv.Itoa(parsed),
		}),
		scope: entry.scope,
	}
	if len(restSegs) == 0 {
		if existing, exists := idx.elements[parsed]; !exists || this.isHigherOverridePrecedence(candidate, existing) {
			idx.elements[parsed] = candidate
		}
		return
	}
	fieldMap := idx.fields[parsed]
	if fieldMap == nil {
		fieldMap = map[string]overrideEntry{}
		idx.fields[parsed] = fieldMap
	}
	encoded := this.encodeOverrideSegments(restSegs)
	if existing, exists := fieldMap[encoded]; !exists || this.isHigherOverridePrecedence(candidate, existing) {
		fieldMap[encoded] = candidate
	}
}

// buildSliceOverrideIndex scans this container's overrides once for slice field key and builds
// an element-indexed map of exact whole-element overrides and field-scoped overrides with
// unified multi-level precedence.
func (this *Config) buildSliceOverrideIndex(key string) *sliceOverrideIndex {
	idx := &sliceOverrideIndex{
		elements: map[int]overrideEntry{},
		fields:   map[int]map[string]overrideEntry{},
	}
	if len(this.overrides) == 0 {
		return idx
	}
	lower := String(key).ToLowerCase().String()
	for i := range this.overrides {
		entry := this.overrides[i]
		if len(entry.segments) < 2 || entry.segments[0] != lower {
			continue
		}
		this.indexSliceOverrideEntry(idx, entry.segments[1], entry.segments[2:], entry)
	}
	return idx
}

// buildDirectSliceOverrideIndex indexes overrides whose leading segment is a slice index
// (used when decoding nested slice elements whose outer index prefix was already stripped).
func (this *Config) buildDirectSliceOverrideIndex() *sliceOverrideIndex {
	idx := &sliceOverrideIndex{
		elements: map[int]overrideEntry{},
		fields:   map[int]map[string]overrideEntry{},
	}
	for i := range this.overrides {
		entry := this.overrides[i]
		this.indexSliceOverrideEntry(idx, entry.segments[0], entry.segments[1:], entry)
	}
	return idx
}

// applySliceIndexOverrides copies the pre-indexed field-scoped overrides for elemIdx into target,
// incrementing inheritance scope depth while preserving segment sequences and prefix precedence ranks.
func (this *Config) applySliceIndexOverrides(target *Config, idx *sliceOverrideIndex, elemIdx int) {
	for _, entry := range idx.fields[elemIdx] {
		entry.scope++
		target.upsertOverride(entry)
	}
}

// newSubConfigFromMap creates an isolated child Config from a literal map entry,
// deep-cloning its backing map and propagating overrides scoped to key.
func (this *Config) newSubConfigFromMap(key string, m map[string]any) *Config {
	s := this.newChildConfig()
	s.config = NewHashMapFor(this.deepCloneMap(m))
	s.result = NewHashMapFor(this.deepCloneMap(m))
	this.copyOverridesForKey(s, key)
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
	retainedSegment := ""
	if wrappedSlice {
		retainedSegment = String(segments[len(segments)-1]).ToLowerCase().String()
	}
	this.copyOverridesForSegments(s, segments, sliceIndices, retainedSegment)
	return s, nil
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
