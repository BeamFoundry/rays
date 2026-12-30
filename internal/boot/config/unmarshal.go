package config

import (
	"encoding"
	"fmt"
	"reflect"
	"strings"

	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/util"
)

var textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()

type fieldKeyResolver func(*reflect.StructField) string

type unmarshalMode struct {
	resolveKey   fieldKeyResolver
	exportedOnly bool
}

var (
	exactUnmarshalMode = unmarshalMode{
		resolveKey:   exactFieldKey,
		exportedOnly: false,
	}
	exportedUnmarshalMode = unmarshalMode{
		resolveKey:   exportedFieldKey,
		exportedOnly: true,
	}
)

// configUnmarshaler maps configuration store entries and overrides into strongly-typed Go structs.
type configUnmarshaler struct {
	converter valueConverter
	store     *configStore
	overrides *overrideStore
	validator *configValidator
}

func newConfigUnmarshaler(store *configStore, overrides *overrideStore, validator *configValidator) *configUnmarshaler {
	return &configUnmarshaler{
		store:     store,
		overrides: overrides,
		validator: validator,
	}
}

func exactFieldKey(field *reflect.StructField) string {
	return field.Name
}

func exportedFieldKey(field *reflect.StructField) string {
	if tag, ok := field.Tag.Lookup("config"); ok && tag != "" {
		return tag
	}
	if tag, ok := field.Tag.Lookup("private"); ok && tag != "" {
		return tag
	}
	return utils.LowerCamelCase(field.Name)
}

func validateUnmarshalTarget(obj any) Error {
	if obj == nil {
		return NewError(configErrorName, "object must be a non-nil pointer to a struct")
	}

	val := reflect.ValueOf(obj)
	if val.Kind() != reflect.Pointer {
		return NewError(configErrorName, "object must be a pointer")
	}
	if val.IsNil() || val.Elem().Kind() != reflect.Struct {
		return NewError(configErrorName, "object must be a non-nil pointer to a struct")
	}
	return nil
}

// unmarshal maps active configuration values into the fields of the target struct pointer
// and validates the resulting structure using defined validation tags.
func (this *configUnmarshaler) unmarshal(obj any) Error {
	if err := validateUnmarshalTarget(obj); err != nil {
		return err
	}

	if err := this.unmarshalWithMode(obj, exactUnmarshalMode); err != nil {
		err.LogErrorWithStackTrace()
		return err
	}

	return this.validator.validate(obj)
}

// unmarshalExported maps active configuration values into exported struct fields using
// `config` tag, `private` tag, or acronym-aware lowerCamelCase key resolution, without
// running struct validation. Unexported fields are skipped at every recursion depth.
func (this *configUnmarshaler) unmarshalExported(obj any) Error {
	if err := validateUnmarshalTarget(obj); err != nil {
		return err
	}
	return this.unmarshalWithMode(obj, exportedUnmarshalMode)
}

// childForMap builds an isolated child unmarshaler backed by a deep clone of m with overrides scoped to key.
func (this *configUnmarshaler) childForMap(key string, m map[string]any) *configUnmarshaler {
	childState := newConfigState(this.store.state.getLogger())
	childStore := newConfigStore(childState)
	childStore.config = NewHashMapFor(deepCloneMap(m))
	childStore.result = NewHashMapFor(deepCloneMap(m))
	childOverrides := newOverrideStore(childState)
	this.overrides.copyWithPrefix(childOverrides, key)
	return newConfigUnmarshaler(childStore, childOverrides, this.validator)
}

// childMapSubConfig extracts a nested map section for literal key, rejecting slices and scalars.
func (this *configUnmarshaler) childMapSubConfig(key string) (*configUnmarshaler, Error) {
	segments := []string{key}
	fullKey := formatBracketSegment(key)
	sliceIndices := map[int]int{}
	subMap, wrappedSlice, err := getMapValue(this.store.activeConfig().Map(), segments, fullKey, 0, sliceIndices)
	if err != nil {
		return nil, err
	}
	if wrappedSlice {
		return nil, NewInvalidTypeKeyError(key, fullKey)
	}
	childState := newConfigState(this.store.state.getLogger())
	childStore := newConfigStore(childState)
	childStore.config = NewHashMapFor(deepCloneMap(subMap))
	childStore.result = NewHashMapFor(deepCloneMap(subMap))
	childOverrides := newOverrideStore(childState)
	this.overrides.copyForSegments(childOverrides, segments, sliceIndices, len(segments))
	return newConfigUnmarshaler(childStore, childOverrides, this.validator), nil
}

// unmarshalWithMode recursively maps nested configuration values into the target struct
// pointer's fields, slices, and maps using mode to select keys and field visibility.
func (this *configUnmarshaler) unmarshalWithMode(obj any, mode unmarshalMode) Error {
	structType := reflect.TypeOf(obj).Elem()
	structVal := reflect.ValueOf(obj).Elem()

	for i := range structType.NumField() {
		field := structType.Field(i)
		if mode.exportedOnly && !field.IsExported() {
			continue
		}
		target := UnprotectValue(structVal.Field(i))
		if err := this.unmarshalField(&field, mode.resolveKey(&field), target, mode); err != nil {
			return err
		}
	}
	return nil
}

// unmarshalField dispatches unmarshaling of a single struct field according to its reflected kind.
func (this *configUnmarshaler) unmarshalField(field *reflect.StructField, key string, target reflect.Value, mode unmarshalMode) Error {
	switch {
	case isNestedStruct(field.Type):
		return this.unmarshalStructField(key, target, mode)
	case isNestedStructPointer(field.Type):
		return this.unmarshalStructPointerField(key, target, mode)
	case field.Type.Kind() == reflect.Slice:
		if this.isStringBackedByteSlice(field, key) {
			return this.unmarshalScalarField(field, key, target)
		}
		return this.unmarshalSliceField(field, key, target, mode)
	case field.Type.Kind() == reflect.Map:
		return this.unmarshalMapField(field, key, target, mode)
	default:
		return this.unmarshalScalarField(field, key, target)
	}
}

// isStringBackedByteSlice reports whether field is a []byte whose active config value or override
// should be decoded via string-to-[]byte scalar conversion rather than sequence decoding.
func (this *configUnmarshaler) isStringBackedByteSlice(field *reflect.StructField, key string) bool {
	if field.Type != reflect.TypeFor[[]byte]() {
		return false
	}
	active := this.store.activeConfig()
	if !active.ContainsKey(key) {
		return false
	}
	if _, hasOverride := this.overrides.resolveExactKey(key); hasOverride {
		return true
	}
	v, ok := active.Get(key).Get()
	return ok && reflect.TypeOf(v).Kind() == reflect.String
}

// unmarshalStructField unmarshals a nested configuration subtree into a struct field.
func (this *configUnmarshaler) unmarshalStructField(name string, target reflect.Value, mode unmarshalMode) Error {
	if _, ok := this.store.activeConfig().Get(name).Get(); !ok {
		return nil
	}
	s, err := this.childMapSubConfig(name)
	if err != nil {
		return err
	}
	return s.unmarshalWithMode(target.Addr().Interface(), mode)
}

// unmarshalStructPointerField allocates and unmarshals a nested configuration subtree into a pointer-to-struct field.
func (this *configUnmarshaler) unmarshalStructPointerField(name string, target reflect.Value, mode unmarshalMode) Error {
	if _, ok := this.store.activeConfig().Get(name).Get(); !ok {
		return nil
	}
	s, err := this.childMapSubConfig(name)
	if err != nil {
		return err
	}
	ptr := reflect.New(target.Type().Elem())
	if mode.exportedOnly && !target.IsNil() {
		ptr.Elem().Set(target.Elem())
	}
	if err := s.unmarshalWithMode(ptr.Interface(), mode); err != nil {
		return err
	}
	target.Set(ptr)
	return nil
}

// splitCSVElements splits a comma-separated string into trimmed element strings,
// returning an empty slice for blank input.
func splitCSVElements(raw string) []any {
	if strings.TrimSpace(raw) == "" {
		return []any{}
	}
	parts := strings.Split(raw, ",")
	elems := make([]any, 0, len(parts))
	for _, part := range parts {
		elems = append(elems, strings.TrimSpace(part))
	}
	return elems
}

// unmarshalCSVSlice converts pre-split comma-separated scalar values directly into target.
func (this *configUnmarshaler) unmarshalCSVSlice(raw string, sliceType reflect.Type, target reflect.Value) Error {
	elems := splitCSVElements(raw)
	elemType := sliceType.Elem()
	slice := reflect.MakeSlice(sliceType, 0, len(elems))
	for _, elem := range elems {
		val, err := this.converter.convertValue(elem, elemType)
		if err != nil {
			return err
		}
		slice = reflect.Append(slice, val)
	}
	target.Set(slice)
	return nil
}

// unmarshalSliceField unmarshals a configuration sequence (or comma-separated scalar string)
// into a slice of structs, maps, or scalars.
func (this *configUnmarshaler) unmarshalSliceField(field *reflect.StructField, key string, target reflect.Value, mode unmarshalMode) Error {
	active := this.store.activeConfig()
	if !active.ContainsKey(key) {
		return nil
	}

	elemType := field.Type.Elem()
	rawVal, hasVal := active.Get(key).Get()
	if isScalarSliceElement(elemType) {
		if ov, hasOv := this.overrides.resolveExactKey(key); hasOv {
			return this.unmarshalCSVSlice(ov, field.Type, target)
		}
		if hasVal {
			if strVal, isStr := rawVal.(string); isStr {
				rawVal = splitCSVElements(strVal)
			}
		}
	}

	vals, ok := rawVal.([]any)
	if !ok {
		return nil
	}
	vals = deepCloneSlice(vals)

	slice := reflect.MakeSlice(field.Type, 0, len(vals))
	sliceOverrides := this.overrides.buildSliceIndex(key)
	for i, v := range vals {
		if o, ok := sliceOverrides.elements[i]; ok {
			if isNestedMap(elemType) || isNestedStruct(elemType) {
				return NewError(conversionErrorName, fmt.Sprintf("cannot convert value of type %T to %v", o.value, elemType))
			}
			v = o.value
		}
		switch {
		case elemType.Kind() == reflect.Struct && (isNestedStruct(elemType) || isMapValue(v)):
			elem, ok, err := this.unmarshalSliceStructElement(sliceOverrides, i, v, elemType, mode)
			if err != nil {
				return err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		case elemType.Kind() == reflect.Map && (isNestedMap(elemType) || isMapValue(v)):
			elem, ok, err := this.unmarshalSliceMapElement(sliceOverrides, i, v, elemType)
			if err != nil {
				return err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		default:
			val, err := this.converter.convertValue(v, elemType)
			if err != nil {
				return err
			}
			slice = reflect.Append(slice, val)
		}
	}
	target.Set(slice)
	return nil
}

// unmarshalSliceStructElement unmarshals a single map entry from a configuration slice into a struct element,
// supporting util.MapEntry shorthand and pre-indexed overrides.
func (this *configUnmarshaler) unmarshalSliceStructElement(sliceOverrides *sliceOverrideIndex, idx int, raw any, elemType reflect.Type, mode unmarshalMode) (reflect.Value, bool, Error) {
	c, ok := raw.(map[string]any)
	if !ok {
		return reflect.Value{}, false, nil
	}

	childState := newConfigState(this.store.state.getLogger())
	childStore := newConfigStore(childState)
	if len(c) == 1 && isMapEntryStruct(elemType) {
		for entryKey, entryValue := range c {
			childStore.config.Put("key", entryKey)
			childStore.config.Put("value", entryValue)
		}
	} else {
		childStore.config.PutAll(NewHashMapFor(c))
	}

	childOverrides := newOverrideStore(childState)
	applySliceIndex(childOverrides, sliceOverrides, idx)
	child := newConfigUnmarshaler(childStore, childOverrides, this.validator)

	e := reflect.New(elemType)
	if err := child.unmarshalWithMode(e.Interface(), mode); err != nil {
		return reflect.Value{}, false, err
	}
	return e.Elem(), true, nil
}

// unmarshalSliceMapElement unmarshals a single map entry from a configuration slice into a typed map element,
// applying pre-indexed overrides.
func (this *configUnmarshaler) unmarshalSliceMapElement(sliceOverrides *sliceOverrideIndex, idx int, raw any, elemType reflect.Type) (reflect.Value, bool, Error) {
	c, ok := raw.(map[string]any)
	if !ok {
		return reflect.Value{}, false, nil
	}

	childState := newConfigState(this.store.state.getLogger())
	childStore := newConfigStore(childState)
	childStore.config.PutAll(NewHashMapFor(c))

	childOverrides := newOverrideStore(childState)
	applySliceIndex(childOverrides, sliceOverrides, idx)
	child := newConfigUnmarshaler(childStore, childOverrides, this.validator)

	m, err := child.unmarshalMapScalarValues(elemType)
	if err != nil {
		return reflect.Value{}, false, err
	}
	return m, true, nil
}

// unmarshalMapField extracts the sub-configuration for a map field and populates the target map.
func (this *configUnmarshaler) unmarshalMapField(field *reflect.StructField, key string, target reflect.Value, mode unmarshalMode) Error {
	if _, ok := this.store.activeConfig().Get(key).Get(); !ok {
		return nil
	}
	s, err := this.childMapSubConfig(key)
	if err != nil {
		return err
	}
	m, err := s.unmarshalMap(field.Type, mode)
	if err != nil {
		return err
	}
	target.Set(m)
	return nil
}

// unmarshalMap unmarshals this configuration's entries into a map of type mapType,
// dispatching according to the map's value type.
func (this *configUnmarshaler) unmarshalMap(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	elemType := mapType.Elem()
	switch {
	case isNestedStruct(elemType):
		return this.unmarshalMapStructValues(mapType, mode)
	case elemType.Kind() == reflect.Pointer && elemType.Elem().Kind() == reflect.Struct:
		return this.unmarshalMapStructPointerValues(mapType, mode)
	case elemType.Kind() == reflect.Map:
		return this.unmarshalNestedMapValues(mapType, mode)
	default:
		return this.unmarshalMapScalarValues(mapType)
	}
}

// setMapEntry inserts val at kval into m after verifying that no earlier source key converted to the same map key.
func setMapEntry(m reflect.Value, seen map[any]string, rawKey string, kval, val reflect.Value) Error {
	keyIface := kval.Interface()
	if prev, exists := seen[keyIface]; exists {
		return NewError(configErrorName, fmt.Sprintf("duplicate map key %v from source keys %q and %q", keyIface, prev, rawKey))
	}
	seen[keyIface] = rawKey
	m.SetMapIndex(kval, val)
	return nil
}

// unmarshalMapStructValues unmarshals each nested map entry into a struct value in mapType.
func (this *configUnmarshaler) unmarshalMapStructValues(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	cfg := this.store.config
	m := reflect.MakeMapWithSize(mapType, cfg.Size())
	seen := make(map[any]string, cfg.Size())
	for k, v := range cfg.Iterator() {
		entryMap, ok := v.(map[string]any)
		if !ok {
			continue
		}
		kval, err := this.converter.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		ptr := reflect.New(mapType.Elem())
		if err := this.childForMap(k, entryMap).unmarshalWithMode(ptr.Interface(), mode); err != nil {
			return reflect.Value{}, err
		}
		if err := setMapEntry(m, seen, k, kval, ptr.Elem()); err != nil {
			return reflect.Value{}, err
		}
	}
	return m, nil
}

// unmarshalMapStructPointerValues unmarshals each entry into a struct pointer value in mapType.
// Object entries are decoded recursively; string entries on TextUnmarshaler pointer types
// are decoded via text conversion; nil entries preserve nil pointers.
func (this *configUnmarshaler) unmarshalMapStructPointerValues(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	cfg := this.store.config
	m := reflect.MakeMapWithSize(mapType, cfg.Size())
	seen := make(map[any]string, cfg.Size())
	elemType := mapType.Elem()
	textDecodable := !isNestedStructPointer(elemType)
	for k, v := range cfg.Iterator() {
		kval, err := this.converter.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		if textDecodable {
			if o, ok := this.overrides.resolveExactKey(k); ok {
				v = o
			}
		}
		if v == nil {
			if err := setMapEntry(m, seen, k, kval, reflect.Zero(elemType)); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		if entryMap, ok := v.(map[string]any); ok {
			ptr := reflect.New(elemType.Elem())
			if err := this.childForMap(k, entryMap).unmarshalWithMode(ptr.Interface(), mode); err != nil {
				return reflect.Value{}, err
			}
			if err := setMapEntry(m, seen, k, kval, ptr); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		if textDecodable {
			val, err := this.converter.convertValue(v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if err := setMapEntry(m, seen, k, kval, val); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		return reflect.Value{}, NewInvalidTypeKeyError(k, k)
	}
	return m, nil
}

// unmarshalNestedMapValues recursively unmarshals each nested map entry into a map value in mapType.
func (this *configUnmarshaler) unmarshalNestedMapValues(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	cfg := this.store.config
	m := reflect.MakeMapWithSize(mapType, cfg.Size())
	seen := make(map[any]string, cfg.Size())
	for k, v := range cfg.Iterator() {
		entryMap, ok := v.(map[string]any)
		if !ok {
			continue
		}
		kval, err := this.converter.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		val, err := this.childForMap(k, entryMap).unmarshalMap(mapType.Elem(), mode)
		if err != nil {
			return reflect.Value{}, err
		}
		if err := setMapEntry(m, seen, k, kval, val); err != nil {
			return reflect.Value{}, err
		}
	}
	return m, nil
}

// unmarshalMapScalarValues unmarshals key-value entries into a map of convertible key and scalar value types,
// applying matching overrides.
func (this *configUnmarshaler) unmarshalMapScalarValues(mapType reflect.Type) (reflect.Value, Error) {
	cfg := this.store.config
	m := reflect.MakeMapWithSize(mapType, cfg.Size())
	seen := make(map[any]string, cfg.Size())
	for k, v := range cfg.Iterator() {
		kval, err := this.converter.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		if o, ok := this.overrides.resolveExactKey(k); ok {
			v = o
		}
		val, err := this.converter.convertValue(v, mapType.Elem())
		if err != nil {
			return reflect.Value{}, err
		}
		if err := setMapEntry(m, seen, k, kval, val); err != nil {
			return reflect.Value{}, err
		}
	}
	return m, nil
}

// unmarshalScalarField resolves a direct configuration value (and any override) for field and converts it into target.
func (this *configUnmarshaler) unmarshalScalarField(field *reflect.StructField, key string, target reflect.Value) Error {
	active := this.store.activeConfig()
	if !active.ContainsKey(key) {
		return nil
	}
	v, ok := active.Get(key).Get()
	if o, hasOverride := this.overrides.resolveExactKey(key); hasOverride {
		v = o
	} else if !ok {
		return nil
	}
	val, err := this.converter.convertValue(v, field.Type)
	if err != nil {
		return err
	}
	if val.IsValid() {
		target.Set(val)
	}
	return nil
}

// isNestedStruct reports whether t is a struct type that should be unmarshaled recursively
// rather than via encoding.TextUnmarshaler.
func isNestedStruct(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// isNestedMap reports whether t is a map type that should be unmarshaled as a key-value mapping
// rather than via encoding.TextUnmarshaler.
func isNestedMap(t reflect.Type) bool {
	return t.Kind() == reflect.Map && !reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// isNestedStructPointer reports whether t is a pointer-to-struct type that should be unmarshaled recursively
// rather than via encoding.TextUnmarshaler.
func isNestedStructPointer(t reflect.Type) bool {
	return t.Kind() == reflect.Pointer &&
		t.Elem().Kind() == reflect.Struct &&
		!t.Implements(textUnmarshalerType) &&
		!t.Elem().Implements(textUnmarshalerType)
}

// isMapEntryStruct reports whether t is a util.MapEntry struct with key and value fields.
func isMapEntryStruct(t reflect.Type) bool {
	_, hasKey := t.FieldByName("key")
	_, hasValue := t.FieldByName("value")
	return hasKey && hasValue && Strings(t.String()).HasPrefix("util.MapEntry[")
}

// isScalarSliceElement reports whether t is a scalar element type (primitive, pointer to primitive,
// []byte, or encoding.TextUnmarshaler) eligible for comma-separated string slice decoding.
func isScalarSliceElement(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[[]byte]() || reflect.PointerTo(t).Implements(textUnmarshalerType) {
		return true
	}
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64,
		reflect.String:
		return true
	default:
		return false
	}
}

// isMapValue reports whether v is a string-keyed configuration object map.
func isMapValue(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}
