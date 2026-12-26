package config

import (
	"encoding"
	"fmt"
	"reflect"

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

// Unmarshal maps active configuration values into the fields of the target struct pointer
// and validates the resulting structure using defined validation tags.
func (this *Config) Unmarshal(obj any) Error {
	if err := validateUnmarshalTarget(obj); err != nil {
		return err
	}

	if err := this.unmarshalWithMode(obj, exactUnmarshalMode); err != nil {
		err.LogErrorWithStackTrace()
		return err
	}

	return this.validate(obj)
}

// UnmarshalExported maps active configuration values into exported struct fields using
// `config` tag, `private` tag, or acronym-aware lowerCamelCase key resolution, without
// running struct validation. Unexported fields are skipped at every recursion depth.
func (this *Config) UnmarshalExported(obj any) Error {
	if err := validateUnmarshalTarget(obj); err != nil {
		return err
	}
	return this.unmarshalWithMode(obj, exportedUnmarshalMode)
}

func validateUnmarshalTarget(obj any) Error {
	if obj == nil {
		return NewError("configError", "object must be a non-nil pointer to a struct")
	}

	val := reflect.ValueOf(obj)
	if val.Kind() != reflect.Pointer {
		return NewError("configError", "object must be a pointer")
	}
	if val.IsNil() || val.Elem().Kind() != reflect.Struct {
		return NewError("configError", "object must be a non-nil pointer to a struct")
	}
	return nil
}

// unmarshalWithMode recursively maps nested configuration values into the target struct
// pointer's fields, slices, and maps using mode to select keys and field visibility.
func (this *Config) unmarshalWithMode(obj any, mode unmarshalMode) Error {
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
func (this *Config) unmarshalField(field *reflect.StructField, key string, target reflect.Value, mode unmarshalMode) Error {
	switch {
	case this.isNestedStruct(field.Type):
		return this.unmarshalStructField(key, target, mode)
	case this.isNestedStructPointer(field.Type):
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
func (this *Config) isStringBackedByteSlice(field *reflect.StructField, key string) bool {
	if field.Type != reflect.TypeFor[[]byte]() {
		return false
	}
	active := this.getActiveConfig()
	if !active.ContainsKey(key) {
		return false
	}
	override := this.encodeOverrideSegment(key)
	if _, hasOverride := this.overrides[override]; hasOverride {
		return true
	}
	v, ok := active.Get(key).Get()
	return ok && reflect.TypeOf(v).Kind() == reflect.String
}

// unmarshalStructField unmarshals a nested configuration subtree into a struct field.
func (this *Config) unmarshalStructField(name string, target reflect.Value, mode unmarshalMode) Error {
	if _, ok := this.getActiveConfig().Get(name).Get(); !ok {
		return nil
	}
	s, err := this.GetMapSubConfig("[" + name + "]")
	if err != nil {
		return err
	}
	return s.unmarshalWithMode(target.Addr().Interface(), mode)
}

// unmarshalStructPointerField allocates and unmarshals a nested configuration subtree into a pointer-to-struct field.
func (this *Config) unmarshalStructPointerField(name string, target reflect.Value, mode unmarshalMode) Error {
	if _, ok := this.getActiveConfig().Get(name).Get(); !ok {
		return nil
	}
	s, err := this.GetMapSubConfig("[" + name + "]")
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

// unmarshalSliceField unmarshals a configuration sequence into a slice of structs, maps, or scalars.
func (this *Config) unmarshalSliceField(field *reflect.StructField, key string, target reflect.Value, mode unmarshalMode) Error {
	subkey, err := this.GetSubConfig("[" + key + "]")
	if err != nil {
		// Missing or non-slice section leaves the slice field unset.
		//nolint:nilerr // Intentionally ignore absent or mismatched slice sections.
		return nil
	}
	// GetSubConfig will create the key, no need to check for it.
	cfg, _ := subkey.config.Get(key).Get()

	vals, ok := cfg.([]any)
	if !ok {
		return nil
	}

	elemType := field.Type.Elem()
	slice := reflect.MakeSlice(field.Type, 0, len(vals))
	sliceOverrides := this.buildSliceOverrideIndex(key)
	for i, v := range vals {
		if o, ok := sliceOverrides.elements[i]; ok {
			if this.isNestedMap(elemType) || this.isNestedStruct(elemType) {
				return NewError(conversionErrorName, fmt.Sprintf("cannot convert value of type %T to %v", o.value, elemType))
			}
			v = o.value
		}
		switch {
		case elemType.Kind() == reflect.Struct && (this.isNestedStruct(elemType) || this.isMapValue(v)):
			elem, ok, err := this.unmarshalSliceStructElement(sliceOverrides, i, v, elemType, mode)
			if err != nil {
				return err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		case elemType.Kind() == reflect.Map && (this.isNestedMap(elemType) || this.isMapValue(v)):
			elem, ok, err := this.unmarshalSliceMapElement(sliceOverrides, i, v, elemType)
			if err != nil {
				return err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		default:
			val, err := this.convertValue(v, elemType)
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
func (this *Config) unmarshalSliceStructElement(sliceOverrides *sliceOverrideIndex, idx int, raw any, elemType reflect.Type, mode unmarshalMode) (reflect.Value, bool, Error) {
	c, ok := raw.(map[string]any)
	if !ok {
		return reflect.Value{}, false, nil
	}

	s := this.newChildConfig()
	if len(c) == 1 && this.isMapEntryStruct(elemType) {
		for entryKey, entryValue := range c {
			s.config.Put("key", entryKey)
			s.config.Put("value", entryValue)
		}
	} else {
		s.config.PutAll(NewHashMapFor(c))
	}

	this.applySliceIndexOverrides(s, sliceOverrides, idx)

	e := reflect.New(elemType)
	if err := s.unmarshalWithMode(e.Interface(), mode); err != nil {
		return reflect.Value{}, false, err
	}
	return e.Elem(), true, nil
}

// unmarshalSliceMapElement unmarshals a single map entry from a configuration slice into a typed map element,
// applying pre-indexed overrides.
func (this *Config) unmarshalSliceMapElement(sliceOverrides *sliceOverrideIndex, idx int, raw any, elemType reflect.Type) (reflect.Value, bool, Error) {
	c, ok := raw.(map[string]any)
	if !ok {
		return reflect.Value{}, false, nil
	}

	s := this.newChildConfig()
	s.config.PutAll(NewHashMapFor(c))

	this.applySliceIndexOverrides(s, sliceOverrides, idx)

	m, err := s.unmarshalMapScalarValues(elemType)
	if err != nil {
		return reflect.Value{}, false, err
	}
	return m, true, nil
}

// unmarshalMapField extracts the sub-configuration for a map field and populates the target map.
func (this *Config) unmarshalMapField(field *reflect.StructField, key string, target reflect.Value, mode unmarshalMode) Error {
	if _, ok := this.getActiveConfig().Get(key).Get(); !ok {
		return nil
	}
	s, err := this.GetMapSubConfig("[" + key + "]")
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
func (this *Config) unmarshalMap(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	elemType := mapType.Elem()
	switch {
	case this.isNestedStruct(elemType):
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
func (this *Config) setMapEntry(m reflect.Value, seen map[any]string, rawKey string, kval, val reflect.Value) Error {
	keyIface := kval.Interface()
	if prev, exists := seen[keyIface]; exists {
		return NewError("configError", fmt.Sprintf("duplicate map key %v from source keys %q and %q", keyIface, prev, rawKey))
	}
	seen[keyIface] = rawKey
	m.SetMapIndex(kval, val)
	return nil
}

// unmarshalMapStructValues unmarshals each nested map entry into a struct value in mapType.
func (this *Config) unmarshalMapStructValues(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	m := reflect.MakeMapWithSize(mapType, this.config.Size())
	seen := make(map[any]string, this.config.Size())
	for k, v := range this.config.Iterator() {
		entryMap, ok := v.(map[string]any)
		if !ok {
			continue
		}
		kval, err := this.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		ptr := reflect.New(mapType.Elem())
		if err := this.newSubConfigFromMap(k, entryMap).unmarshalWithMode(ptr.Interface(), mode); err != nil {
			return reflect.Value{}, err
		}
		if err := this.setMapEntry(m, seen, k, kval, ptr.Elem()); err != nil {
			return reflect.Value{}, err
		}
	}
	return m, nil
}

// unmarshalMapStructPointerValues unmarshals each entry into a struct pointer value in mapType.
// Object entries are decoded recursively; string entries on TextUnmarshaler pointer types
// are decoded via text conversion; nil entries preserve nil pointers.
func (this *Config) unmarshalMapStructPointerValues(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	m := reflect.MakeMapWithSize(mapType, this.config.Size())
	seen := make(map[any]string, this.config.Size())
	elemType := mapType.Elem()
	textDecodable := !this.isNestedStructPointer(elemType)
	for k, v := range this.config.Iterator() {
		kval, err := this.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		if textDecodable {
			override := this.encodeOverrideSegment(k)
			if o, ok := this.overrides[override]; ok {
				v = o.value
			}
		}
		if v == nil {
			if err := this.setMapEntry(m, seen, k, kval, reflect.Zero(elemType)); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		if entryMap, ok := v.(map[string]any); ok {
			ptr := reflect.New(elemType.Elem())
			if err := this.newSubConfigFromMap(k, entryMap).unmarshalWithMode(ptr.Interface(), mode); err != nil {
				return reflect.Value{}, err
			}
			if err := this.setMapEntry(m, seen, k, kval, ptr); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		if textDecodable {
			val, err := this.convertValue(v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if err := this.setMapEntry(m, seen, k, kval, val); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		return reflect.Value{}, NewInvalidTypeKeyError(k, k)
	}
	return m, nil
}

// unmarshalNestedMapValues recursively unmarshals each nested map entry into a map value in mapType.
func (this *Config) unmarshalNestedMapValues(mapType reflect.Type, mode unmarshalMode) (reflect.Value, Error) {
	m := reflect.MakeMapWithSize(mapType, this.config.Size())
	seen := make(map[any]string, this.config.Size())
	for k, v := range this.config.Iterator() {
		entryMap, ok := v.(map[string]any)
		if !ok {
			continue
		}
		kval, err := this.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		val, err := this.newSubConfigFromMap(k, entryMap).unmarshalMap(mapType.Elem(), mode)
		if err != nil {
			return reflect.Value{}, err
		}
		if err := this.setMapEntry(m, seen, k, kval, val); err != nil {
			return reflect.Value{}, err
		}
	}
	return m, nil
}

// unmarshalMapScalarValues unmarshals key-value entries into a map of convertible key and scalar value types,
// applying matching overrides.
func (this *Config) unmarshalMapScalarValues(mapType reflect.Type) (reflect.Value, Error) {
	m := reflect.MakeMapWithSize(mapType, this.config.Size())
	seen := make(map[any]string, this.config.Size())
	for k, v := range this.config.Iterator() {
		kval, err := this.convertValue(k, mapType.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		override := this.encodeOverrideSegment(k)
		if o, ok := this.overrides[override]; ok {
			v = o.value
		}
		val, err := this.convertValue(v, mapType.Elem())
		if err != nil {
			return reflect.Value{}, err
		}
		if err := this.setMapEntry(m, seen, k, kval, val); err != nil {
			return reflect.Value{}, err
		}
	}
	return m, nil
}

// unmarshalScalarField resolves a direct configuration value (and any override) for field and converts it into target.
func (this *Config) unmarshalScalarField(field *reflect.StructField, key string, target reflect.Value) Error {
	active := this.getActiveConfig()
	if !active.ContainsKey(key) {
		return nil
	}
	v, ok := active.Get(key).Get()
	override := this.encodeOverrideSegment(key)
	if o, hasOverride := this.overrides[override]; hasOverride {
		v = o.value
	} else if !ok {
		return nil
	}
	val, err := this.convertValue(v, field.Type)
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
func (this *Config) isNestedStruct(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// isNestedMap reports whether t is a map type that should be unmarshaled as a key-value mapping
// rather than via encoding.TextUnmarshaler.
func (this *Config) isNestedMap(t reflect.Type) bool {
	return t.Kind() == reflect.Map && !reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// isNestedStructPointer reports whether t is a pointer-to-struct type that should be unmarshaled recursively
// rather than via encoding.TextUnmarshaler.
func (this *Config) isNestedStructPointer(t reflect.Type) bool {
	return t.Kind() == reflect.Pointer &&
		t.Elem().Kind() == reflect.Struct &&
		!t.Implements(textUnmarshalerType) &&
		!t.Elem().Implements(textUnmarshalerType)
}

// isMapEntryStruct reports whether t is a util.MapEntry struct with key and value fields.
func (this *Config) isMapEntryStruct(t reflect.Type) bool {
	_, hasKey := t.FieldByName("key")
	_, hasValue := t.FieldByName("value")
	return hasKey && hasValue && Strings(t.String()).HasPrefix("util.MapEntry[")
}

// isMapValue reports whether v is a string-keyed configuration object map.
func (this *Config) isMapValue(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}
