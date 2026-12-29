package config

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"unicode"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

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

// overrideStore manages programmatic configuration overrides and shares path/key-replacement
// semantics with flat property-file overlays.
type overrideStore struct {
	state     *configState
	overrides map[string]overrideValue
}

// newOverrideStore constructs an empty overrideStore synchronized through state.
func newOverrideStore(state *configState) *overrideStore {
	return &overrideStore{
		state:     state,
		overrides: map[string]overrideValue{},
	}
}

// add registers a key-value override after checking mutability and path validity.
func (this *overrideStore) add(key, value string) Error {
	return this.state.withMutationLock(func() Error {
		segments, err := parsePath(key)
		if err != nil {
			return err
		}
		lower := lowerSegments(segments)
		this.overrides[encodeOverrideKey(lower)] = overrideValue{
			value:    value,
			segments: lower,
		}
		return nil
	})
}

// clear removes all registered overrides. Caller must hold state.lock.
func (this *overrideStore) clear() {
	clear(this.overrides)
}

// resolveExactKey looks up a single-segment override by key (case-insensitive).
func (this *overrideStore) resolveExactKey(key string) (string, bool) {
	if len(this.overrides) == 0 {
		return "", false
	}
	ov, ok := this.overrides[encodeOverrideSegment(key)]
	return ov.value, ok
}

// isHigherPriority reports whether cand outranks existing under the unified override precedence:
// closer registration scope wins first (child-local overrides outrank ancestor overrides even across
// map boundaries); within the same scope, earlier slice levels are compared outer-to-inner with
// canonical "N" beating aliases and lexicographically smaller alias tokens winning among aliases.
func isHigherPriority(cand, existing *overrideValue) bool {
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

// matchOverridePrefix matches the first len(lowerSegs) elements of ovSegments against
// lowerSegs, comparing slice index positions numerically when present in sliceIndices.
func matchOverridePrefix(ovSegments, lowerSegs []string, sliceIndices map[int]int) ([]sliceMatchRank, bool) {
	var ranks []sliceMatchRank
	for i, seg := range lowerSegs {
		if idx, isSlice := sliceIndices[i]; isSlice {
			parsedIdx, rank, ok := parseSliceIndexSegment(ovSegments[i])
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

// resolveForSegments resolves the highest-priority exact override matching segments,
// using direct lookup when no slice indices were traversed and unified scope/rank precedence otherwise.
func (this *overrideStore) resolveForSegments(segments []string, sliceIndices map[int]int) (string, bool) {
	if len(this.overrides) == 0 {
		return "", false
	}
	if len(sliceIndices) == 0 {
		if ov, ok := this.overrides[encodeOverrideKey(segments)]; ok {
			return ov.value, true
		}
		return "", false
	}
	lowerSegs := lowerSegments(segments)
	var best overrideValue
	found := false
	for _, ov := range this.overrides {
		if len(ov.segments) != len(lowerSegs) {
			continue
		}
		matchedRanks, ok := matchOverridePrefix(ov.segments, lowerSegs, sliceIndices)
		if !ok {
			continue
		}
		candidate := overrideValue{
			value: ov.value,
			ranks: slices.Concat(ov.ranks, matchedRanks),
			scope: ov.scope,
		}
		if !found || isHigherPriority(&candidate, &best) {
			best = candidate
			found = true
		}
	}
	return best.value, found
}

// copyWithPrefix copies overrides whose leading segment matches key into target,
// stripping that leading segment and incrementing inheritance scope depth.
func (this *overrideStore) copyWithPrefix(target *overrideStore, key string) {
	lowerKey := strings.ToLower(key)
	for _, ov := range this.overrides {
		if len(ov.segments) <= 1 || ov.segments[0] != lowerKey {
			continue
		}
		remSegs := ov.segments[1:]
		target.overrides[encodeOverrideKey(remSegs)] = overrideValue{
			value:    ov.value,
			segments: remSegs,
			ranks:    ov.ranks,
			scope:    ov.scope + 1,
		}
	}
}

// copyForSegments copies overrides matching segments into target, stripping stripCount leading
// segments, incrementing inheritance scope depth, and accumulating outer-to-inner slice match ranks so
// staged traversals resolve the exact same precedence as complete paths.
func (this *overrideStore) copyForSegments(target *overrideStore, segments []string, sliceIndices map[int]int, stripCount int) {
	lowerSegs := lowerSegments(segments)
	for _, ov := range this.overrides {
		if len(ov.segments) <= stripCount {
			continue
		}
		matchedRanks, ok := matchOverridePrefix(ov.segments, lowerSegs, sliceIndices)
		if !ok {
			continue
		}
		remSegs := ov.segments[stripCount:]
		if stripCount < len(lowerSegs) {
			remSegs = slices.Concat([]string{lowerSegs[stripCount]}, ov.segments[len(lowerSegs):])
		}
		remKey := encodeOverrideKey(remSegs)
		candidate := overrideValue{
			value:    ov.value,
			segments: remSegs,
			ranks:    slices.Concat(ov.ranks, matchedRanks),
			scope:    ov.scope + 1,
		}
		if existing, exists := target.overrides[remKey]; !exists || isHigherPriority(&candidate, &existing) {
			target.overrides[remKey] = candidate
		}
	}
}

// recordSliceOverride stores a single matched slice override into idx, appending its slice match rank
// to any inherited outer ranks and resolving conflicts with the unified scope and outer-to-inner precedence.
func recordSliceOverride(idx *sliceOverrideIndex, elemIdx int, rank sliceMatchRank, ov *overrideValue) {
	remSegs := ov.segments[2:]
	candidate := overrideValue{
		value:    ov.value,
		segments: remSegs,
		ranks:    slices.Concat(ov.ranks, []sliceMatchRank{rank}),
		scope:    ov.scope,
	}
	if len(remSegs) == 0 {
		if existing, exists := idx.elements[elemIdx]; !exists || isHigherPriority(&candidate, &existing) {
			idx.elements[elemIdx] = candidate
		}
		return
	}
	suffixKey := encodeOverrideKey(remSegs)
	fieldMap := idx.fields[elemIdx]
	if fieldMap == nil {
		fieldMap = map[string]overrideValue{}
		idx.fields[elemIdx] = fieldMap
	}
	if existing, exists := fieldMap[suffixKey]; !exists || isHigherPriority(&candidate, &existing) {
		fieldMap[suffixKey] = candidate
	}
}

// buildSliceIndex scans this store's overrides once for slice field key and builds
// an element-indexed map of exact whole-element overrides and field-scoped overrides.
func (this *overrideStore) buildSliceIndex(key string) *sliceOverrideIndex {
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
		elemIdx, rank, ok := parseSliceIndexSegment(ov.segments[1])
		if !ok {
			continue
		}
		recordSliceOverride(idx, elemIdx, rank, &ov)
	}
	return idx
}

// applySliceIndex copies the pre-indexed field-scoped overrides for elemIdx into target,
// incrementing their inheritance scope depth.
func applySliceIndex(target *overrideStore, idx *sliceOverrideIndex, elemIdx int) {
	for k, v := range idx.fields[elemIdx] {
		v.scope++
		target.overrides[k] = v
	}
}

type activeProfilesPolicy uint8

const (
	keepActiveProfiles activeProfilesPolicy = iota
	omitActiveProfiles

	// maxPropertySliceLen bounds slice growth from flat property indices to prevent
	// integer overflow and unbounded memory allocation.
	maxPropertySliceLen = 1 << 16
)

// propertyApplier maintains per-map case-fold indices while applying a batch of property entries
// so repeated writes to large maps run in O(1) amortized time per key while preserving exact-case
// priority and deterministic lexicographical tie-breaking.
type propertyApplier struct {
	foldCache map[uintptr]map[string]string
}

func canonicalFoldRune(r rune) rune {
	minR := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < minR {
			minR = f
		}
	}
	return minR
}

func foldKey(s string) string {
	var b bytes.Buffer
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(canonicalFoldRune(r))
	}
	return b.String()
}

func (this *propertyApplier) foldIndexFor(m map[string]any) map[string]string {
	ptr := reflect.ValueOf(m).Pointer()
	if idx, ok := this.foldCache[ptr]; ok {
		return idx
	}
	idx := make(map[string]string, len(m))
	for k := range m {
		folded := foldKey(k)
		if prev, exists := idx[folded]; !exists || k < prev {
			idx[folded] = k
		}
	}
	this.foldCache[ptr] = idx
	return idx
}

func (this *propertyApplier) resolveMapKey(m map[string]any, seg string) string {
	if _, ok := m[seg]; ok {
		return seg
	}
	idx := this.foldIndexFor(m)
	folded := foldKey(seg)
	if existing, ok := idx[folded]; ok {
		return existing
	}
	idx[folded] = seg
	return seg
}

// applyProperties applies ordered key-value entries directly onto root using the shared path rules:
// existing map keys are matched case-insensitively and replaced in place, existing slices are indexed
// and extended as needed, new keys are created with their declared casing (and attached [N] brackets
// create slices), and structural conflicts return an InvalidTypeKeyError.
func applyProperties(root map[string]any, entries []KeyValueEntry[string, string], policy activeProfilesPolicy) Error {
	applier := &propertyApplier{
		foldCache: map[uintptr]map[string]string{},
	}
	for _, entry := range entries {
		fullKey := entry.Key()
		segs, err := parsePathSegments(fullKey)
		if err != nil {
			return err
		}
		if policy == omitActiveProfiles && isActiveProfilesSegments(segs) {
			continue
		}
		if _, err := applier.setPropertyAt(root, segs, 0, entry.Value(), fullKey); err != nil {
			return err
		}
	}
	return nil
}

func isContainerValue(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

func newChildContainer(next pathSegment) any {
	if next.indexBracket {
		return []any{}
	}
	return map[string]any{}
}

func (this *propertyApplier) setPropertyAt(node any, segs []pathSegment, idx int, value, fullKey string) (any, Error) {
	seg := segs[idx]
	isLast := idx == len(segs)-1

	switch container := node.(type) {
	case map[string]any:
		if container == nil {
			container = map[string]any{}
		}
		if seg.indexBracket {
			return nil, NewInvalidTypeKeyError(seg.value, fullKey)
		}
		targetKey := this.resolveMapKey(container, seg.value)
		if isLast {
			if existing, exists := container[targetKey]; exists && isContainerValue(existing) {
				return nil, NewInvalidTypeKeyError(seg.value, fullKey)
			}
			container[targetKey] = value
			return container, nil
		}
		child, exists := container[targetKey]
		if !exists || child == nil {
			child = newChildContainer(segs[idx+1])
		}
		updated, err := this.setPropertyAt(child, segs, idx+1, value, fullKey)
		if err != nil {
			return nil, err
		}
		container[targetKey] = updated
		return container, nil

	case []any:
		sliceIdx, _, ok := parseSliceIndexSegment(seg.value)
		if !ok {
			return nil, NewInvalidTypeKeyError(seg.value, fullKey)
		}
		if sliceIdx >= len(container) {
			if sliceIdx >= maxPropertySliceLen {
				return nil, NewInvalidPathError(fullKey)
			}
			needed := sliceIdx + 1
			if needed <= cap(container) {
				container = container[:needed]
			} else {
				newCap := max(needed, min(cap(container)*2, maxPropertySliceLen))
				grown := make([]any, needed, newCap)
				copy(grown, container)
				container = grown
			}
		}
		if isLast {
			if isContainerValue(container[sliceIdx]) {
				return nil, NewInvalidTypeKeyError(seg.value, fullKey)
			}
			container[sliceIdx] = value
			return container, nil
		}
		child := container[sliceIdx]
		if child == nil {
			child = newChildContainer(segs[idx+1])
		}
		updated, err := this.setPropertyAt(child, segs, idx+1, value, fullKey)
		if err != nil {
			return nil, err
		}
		container[sliceIdx] = updated
		return container, nil

	default:
		return nil, NewInvalidTypeKeyError(segs[idx-1].value, fullKey)
	}
}
