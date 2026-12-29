package config

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strconv"
	"strings"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/util"
)

const (
	activeProfilesRootKey    = "rays"
	activeProfilesSectionKey = "profiles"
	activeProfilesLeafKey    = "active"
	activeProfilesConfigPath = "rays.profiles.active"
)

// configDuplicator defines a configuration duplication rule from a source path to a destination path,
// optionally scoped to an active profile.
type configDuplicator struct {
	from    string
	to      string
	profile string
}

// layerOp represents an ordered configuration operation collected from a filesystem parser
// (either a nested map merge from ConfigurationParser or ordered key-value entries from
// KeyValueConfigurationParser).
type layerOp struct {
	tree    map[string]any
	entries []KeyValueEntry[string, string]
}

// configStore manages configuration sources (filesystems, programmatic maps, profiles, duplicators),
// deep cloning, path traversal, and the InitConfig layering pipeline.
type configStore struct {
	state              *configState
	config             HashMap[string, any]
	profileConfig      HashMap[string, HashMap[string, any]]
	result             HashMap[string, any]
	defaultConfig      HashMap[string, any]
	profiles           []string
	defaultConfigFS    []fs.FS
	duplicators        []configDuplicator
	configFS           []fs.FS
	profilesFromConfig bool
	wrappedSlice       bool
}

// newConfigStore constructs an empty configStore synchronized through state.
func newConfigStore(state *configState) *configStore {
	return &configStore{
		state:           state,
		configFS:        []fs.FS{},
		config:          NewHashMap[string, any](),
		defaultConfigFS: []fs.FS{},
		defaultConfig:   NewHashMap[string, any](),
		duplicators:     []configDuplicator{},
		profileConfig:   NewHashMap[string, HashMap[string, any]](),
		profiles:        []string{},
		result:          NewHashMap[string, any](),
	}
}

// activeConfig returns the merged result map when populated, or the raw config map otherwise.
func (this *configStore) activeConfig() HashMap[string, any] {
	if this.result.Size() > 0 {
		return this.result
	}
	return this.config
}

// clear clears the merged result and any config-derived profiles, resetting initialization state.
func (this *configStore) clear() {
	this.state.lock.Lock()
	defer this.state.lock.Unlock()
	this.result.Clear()
	if this.profilesFromConfig {
		this.profiles = []string{}
		this.profilesFromConfig = false
	}
	this.state.markUninitialized()
}

// reset clears all application configs, profiles, overrides, registered configFS, and test defaults.
func (this *configStore) reset(overrides *overrideStore) {
	this.state.lock.Lock()
	defer this.state.lock.Unlock()
	this.profiles = []string{}
	this.profilesFromConfig = false
	this.config.Clear()
	this.profileConfig.Clear()
	this.result.Clear()
	overrides.clear()
	this.configFS = []fs.FS{}
	this.defaultConfig.Remove("test")
	this.defaultConfigFS = slices.DeleteFunc(this.defaultConfigFS, func(f fs.FS) bool {
		info, err := fs.Stat(f, "testdata")
		return err == nil && info.IsDir()
	})
	this.state.markUninitialized()
}

// addConfigFS registers a filesystem to load application configuration files from.
func (this *configStore) addConfigFS(fsys fs.FS) Error {
	return this.state.withMutationLock(func() Error {
		this.configFS = append(this.configFS, fsys)
		return nil
	})
}

// addDefaultConfigFS registers a filesystem providing default fallback configuration files.
func (this *configStore) addDefaultConfigFS(fsys fs.FS) Error {
	return this.state.withMutationLock(func() Error {
		this.defaultConfigFS = append(this.defaultConfigFS, fsys)
		return nil
	})
}

// loadDefaultConfig merges default fallback configuration values, stripping rays.profiles.active.
func (this *configStore) loadDefaultConfig(cfg map[string]any) Error {
	return this.state.withMutationLock(func() Error {
		this.defaultConfig.Merge(NewHashMapFor(stripActiveProfiles(cfg)))
		return nil
	})
}

// loadDefaultConfigAt merges default fallback configuration values nested under a dot-delimited root path.
func (this *configStore) loadDefaultConfigAt(cfg map[string]any, root string) Error {
	return this.state.withMutationLock(func() Error {
		this.defaultConfig.Merge(NewHashMapFor(stripActiveProfiles(nestMapAt(cfg, root))))
		return nil
	})
}

// copyDefaultConfig registers a duplication rule copying default configuration from one path to another.
func (this *configStore) copyDefaultConfig(from, to, profile string) Error {
	return this.state.withMutationLock(func() Error {
		if _, err := parsePath(from); err != nil {
			return err
		}
		this.duplicators = append(this.duplicators, configDuplicator{
			from:    from,
			to:      to,
			profile: profile,
		})
		return nil
	})
}

// loadConfigRaw merges cfg into the raw config map and, if already populated, the active result map.
func (this *configStore) loadConfigRaw(cfg map[string]any) {
	this.config.Merge(NewHashMapFor(cfg))
	if this.result.Size() > 0 {
		this.result.Merge(NewHashMapFor(deepCloneMap(cfg)))
	}
}

// loadConfig merges application configuration values into the store.
func (this *configStore) loadConfig(cfg map[string]any) Error {
	return this.state.withMutationLock(func() Error {
		this.loadConfigRaw(cfg)
		return nil
	})
}

// loadConfigAt merges application configuration values nested under a dot-delimited root path.
func (this *configStore) loadConfigAt(cfg map[string]any, root string) Error {
	return this.state.withMutationLock(func() Error {
		this.loadConfigRaw(nestMapAt(cfg, root))
		return nil
	})
}

// loadConfigForProfileRaw merges cfg into profileConfig[profile], stripping rays.profiles.active.
func (this *configStore) loadConfigForProfileRaw(cfg map[string]any, profile string) {
	cleaned := stripActiveProfiles(cfg)
	if p, ok := this.profileConfig.Get(profile).Get(); !ok {
		this.profileConfig.Put(profile, NewHashMapFor(cleaned))
	} else {
		p.Merge(NewHashMapFor(cleaned))
	}
}

// loadConfigForProfile merges profile-scoped configuration values into the store.
func (this *configStore) loadConfigForProfile(cfg map[string]any, profile string) Error {
	return this.state.withMutationLock(func() Error {
		this.loadConfigForProfileRaw(cfg, profile)
		return nil
	})
}

// loadConfigForProfileAt merges profile-scoped configuration values nested under a dot-delimited root path.
func (this *configStore) loadConfigForProfileAt(cfg map[string]any, profile, root string) Error {
	return this.state.withMutationLock(func() Error {
		this.loadConfigForProfileRaw(nestMapAt(cfg, root), profile)
		return nil
	})
}

// setActiveProfiles sets the list of active profile names explicitly.
func (this *configStore) setActiveProfiles(profiles []string) Error {
	return this.state.withMutationLock(func() Error {
		this.profiles = profiles
		this.profilesFromConfig = false
		return nil
	})
}

// resolveActiveProfilesFromMap resolves active profiles from an override for
// "rays.profiles.active" or, if no override is registered, from the provided base map.
func resolveActiveProfilesFromMap(root map[string]any, overrides *overrideStore, converter valueConverter) []string {
	segments := []string{activeProfilesRootKey, activeProfilesSectionKey, activeProfilesLeafKey}
	var raw string
	if o, ok := overrides.resolveForSegments(segments, nil); ok {
		raw = o
	} else if v, _, err := resolveValueInMap(root, segments, activeProfilesConfigPath); err == nil {
		if converted, convErr := converter.convert(v, reflect.TypeFor[string]()); convErr == nil {
			raw = converted.String()
		}
	}
	return parseActiveProfiles(raw)
}

// applyProfileLayerOp applies a single profile tree merge or key-value property overlay onto root,
// stripping any rays.profiles.active entry.
func applyProfileLayerOp(root map[string]any, op layerOp) Error {
	if op.tree != nil {
		NewHashMapFor(root).Merge(NewHashMapFor(deepCloneMap(stripActiveProfiles(op.tree))))
		return nil
	}
	return applyProperties(root, op.entries, omitActiveProfiles)
}

// initConfig runs the full layered configuration initialization pipeline:
//  1. Default filesystems (per-FS: JSON -> YAML -> custom ConfigurationParser -> Properties, base only)
//  2. Programmatic default configs (LoadDefaultConfig*)
//  3. Duplicators (CopyDefaultConfig* staged without mutating programmatic sources)
//  4. Base application config (programmatic LoadConfig* + duplicated base, then per-FS base ops)
//  5. Active profile resolution (explicit SetActiveProfiles > AddOverride > base rays.profiles.active)
//  6. Active profile configs in declaration order (programmatic + duplicated, then per-FS profile ops)
func (this *configStore) initConfig(overrides *overrideStore, converter valueConverter) Error {
	this.state.initLock.Lock()
	defer this.state.initLock.Unlock()
	if this.state.isInitialized() {
		return NewError(initializationErrorName, "Container is already initialized")
	}
	this.state.lock.Lock()
	defer this.state.lock.Unlock()

	registry := discoverParsers()

	// 1. Default filesystems (base files only; rays.profiles.active stripped).
	mergedRoot := map[string]any{}
	merged := NewHashMapFor(mergedRoot)
	for _, fsys := range this.defaultConfigFS {
		err := registry.scanFS(
			fsys,
			func(m map[string]any, profile string) {
				if profile == "" {
					merged.Merge(NewHashMapFor(deepCloneMap(stripActiveProfiles(m))))
				}
			},
			func(entries []KeyValueEntry[string, string], profile string) Error {
				if profile != "" {
					return nil
				}
				return applyProperties(mergedRoot, entries, omitActiveProfiles)
			},
		)
		if err != nil {
			return err
		}
	}

	// 2. Programmatic default configs.
	merged.Merge(NewHashMapFor(deepCloneMap(this.defaultConfig.Map())))

	// 3. Stage duplicators from merged defaults without mutating programmatic stores.
	dupBase := NewHashMap[string, any]()
	dupProfiles := map[string]HashMap[string, any]{}
	for _, dup := range this.duplicators {
		err := Try(func() {
			segs := RaiseVal(parsePath(dup.from))
			subMap, _, subErr := getMapValue(mergedRoot, segs, dup.from, 0, map[int]int{})
			RaiseErr(subErr)
			nested := nestMapAt(deepCloneMap(subMap), dup.to)
			if dup.profile == "" {
				dupBase.Merge(NewHashMapFor(nested))
			} else {
				pm, ok := dupProfiles[dup.profile]
				if !ok {
					pm = NewHashMap[string, any]()
					dupProfiles[dup.profile] = pm
				}
				pm.Merge(NewHashMapFor(stripActiveProfiles(nested)))
			}
		})
		if err != nil {
			err.LogError()
		}
	}

	// 4. Base application config: duplicated defaults, then programmatic LoadConfig*, then per-FS base ops.
	merged.Merge(dupBase)
	merged.Merge(NewHashMapFor(deepCloneMap(this.config.Map())))

	profileOps := map[string][]layerOp{}
	for _, fsys := range this.configFS {
		err := registry.scanFS(
			fsys,
			func(m map[string]any, profile string) {
				if profile == "" {
					merged.Merge(NewHashMapFor(deepCloneMap(m)))
					return
				}
				profileOps[profile] = append(profileOps[profile], layerOp{tree: m})
			},
			func(entries []KeyValueEntry[string, string], profile string) Error {
				if profile == "" {
					return applyProperties(mergedRoot, entries, keepActiveProfiles)
				}
				profileOps[profile] = append(profileOps[profile], layerOp{entries: entries})
				return nil
			},
		)
		if err != nil {
			return err
		}
	}

	// 5. Stage active profiles from merged base config when not explicitly set.
	activeProfiles := this.profiles
	derivedFromConfig := this.profilesFromConfig
	if len(activeProfiles) == 0 {
		if resolved := resolveActiveProfilesFromMap(mergedRoot, overrides, converter); len(resolved) > 0 {
			activeProfiles = resolved
			derivedFromConfig = true
			this.state.getLogger().Debug("Config::Activating profiles from rays.profiles.active", "profiles", resolved)
		}
	}

	// 6. Merge active profiles in declaration order (duplicated defaults, programmatic, then per-FS ops).
	for _, profile := range activeProfiles {
		if dupProf, ok := dupProfiles[profile]; ok {
			merged.Merge(dupProf)
		}
		if progProf, ok := this.profileConfig.Get(profile).Get(); ok {
			merged.Merge(NewHashMapFor(deepCloneMap(progProf.Map())))
		}
		for _, op := range profileOps[profile] {
			if err := applyProfileLayerOp(mergedRoot, op); err != nil {
				return err
			}
		}
	}

	// 7. Commit staged result and derived profiles only after all profile operations succeed.
	this.result = merged
	this.profiles = activeProfiles
	this.profilesFromConfig = derivedFromConfig
	this.state.getLogger().Debug("Config::Post-Initialize", "config", this.result)
	this.state.markInitialized()
	return nil
}

// resolveValueBySegments traverses active configuration maps and slices along segments,
// returning the resolved value and recording every segment position that indexed a slice.
func (this *configStore) resolveValueBySegments(segments []string, fullKey string) (val any, sliceIndices map[int]int, err Error) {
	return resolveValueInMap(this.activeConfig().Map(), segments, fullKey)
}

// resolveValueInMap traverses root maps and slices along segments,
// returning the resolved value and recording every segment position that indexed a slice.
func resolveValueInMap(root map[string]any, segments []string, fullKey string) (val any, sliceIndices map[int]int, err Error) {
	cur := any(root)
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

// getMapValue traverses nested maps and slices in m along the decoded path segments,
// recording in sliceIndices the segment positions that traversed a slice and their parsed index.
// wrappedSlice reports whether the returned map wraps a terminal slice under its own field name.
func getMapValue(m map[string]any, keys []string, fullKey string, offset int, sliceIndices map[int]int) (result map[string]any, wrappedSlice bool, err Error) {
	cur := any(m)
	prevKey := ""
	for i, k := range keys {
		switch container := cur.(type) {
		case map[string]any:
			next, ok := container[k]
			if !ok {
				return nil, false, NewKeyNotFoundError(k, fullKey)
			}
			cur = next
		case []any:
			idx, convErr := strconv.Atoi(k)
			if convErr != nil {
				if errors.Is(convErr, strconv.ErrRange) {
					return nil, false, NewKeyNotFoundError(k, fullKey)
				}
				return nil, false, NewInvalidTypeKeyError(prevKey, fullKey)
			}
			if idx < 0 || idx >= len(container) {
				return nil, false, NewKeyNotFoundError(k, fullKey)
			}
			sliceIndices[offset+i] = idx
			cur = container[idx]
		default:
			return nil, false, NewInvalidTypeKeyError(prevKey, fullKey)
		}
		prevKey = k
	}
	switch val := cur.(type) {
	case map[string]any:
		return val, false, nil
	case []any:
		// Unmarshal will always show the last key.
		return map[string]any{prevKey: val}, true, nil
	default:
		return nil, false, NewInvalidTypeKeyError(prevKey, fullKey)
	}
}

// nestMapAt wraps cfg inside nested maps along the dot-separated root path.
func nestMapAt(cfg map[string]any, root string) map[string]any {
	elems := strings.Split(root, ".")
	for _, e := range slices.Backward(elems) {
		cfg = map[string]any{e: cfg}
	}
	return cfg
}

// stripActiveProfiles returns a copy of cfg with "rays.profiles.active" removed
// (pruning any parent "profiles" or "rays" maps that become empty), or returns cfg
// unchanged when that path is not present.
func stripActiveProfiles(cfg map[string]any) map[string]any {
	raysMap, ok := cfg[activeProfilesRootKey].(map[string]any)
	if !ok {
		return cfg
	}
	profilesMap, ok := raysMap[activeProfilesSectionKey].(map[string]any)
	if !ok {
		return cfg
	}
	if _, ok := profilesMap[activeProfilesLeafKey]; !ok {
		return cfg
	}
	cleaned := deepCloneMap(cfg)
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
func parseActiveProfiles(raw string) []string {
	var profiles []string
	for p := range strings.SplitSeq(raw, ",") {
		p = strings.TrimSpace(p)
		if p != "" && !slices.Contains(profiles, p) {
			profiles = append(profiles, p)
		}
	}
	return profiles
}

// deepCloneMap returns an independent deep copy of the provided string-to-any map,
// cloning any nested maps or slices recursively.
func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	cp := make(map[string]any, len(m))
	for k, v := range m {
		cp[k] = deepCloneValue(v)
	}
	return cp
}

// deepCloneSlice returns an independent deep copy of the provided slice,
// cloning any nested maps or slices recursively.
func deepCloneSlice(s []any) []any {
	if s == nil {
		return nil
	}
	cp := make([]any, len(s))
	for i, v := range s {
		cp[i] = deepCloneValue(v)
	}
	return cp
}

// deepCloneValue returns a deep copy of v if v is a map[string]any or []any,
// or returns v unaltered if it is an immutable scalar type.
func deepCloneValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return deepCloneMap(val)
	case []any:
		return deepCloneSlice(val)
	default:
		return v
	}
}
