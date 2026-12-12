package config

import (
	"encoding"
	"fmt"
	"reflect"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/util"
)

var textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()

// Unmarshal maps active configuration values into the fields of the target struct pointer
// and validates the resulting structure using defined validation tags.
func (this *Config) Unmarshal(obj any) Error {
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

	if err := this.unmarshal(obj); err != nil {
		err.LogErrorWithStackTrace()
		return err
	}

	return this.validate(obj)
}

// unmarshal recursively maps nested configuration values into the target struct pointer's
// fields, slices, and maps, applying custom type conversions and dot-notated key overrides.
func (this *Config) unmarshal(obj any) Error {
	structType := reflect.TypeOf(obj).Elem()
	structVal := reflect.ValueOf(obj).Elem()

	for i := range structType.NumField() {
		field := structType.Field(i)
		target := UnprotectValue(structVal.Field(i))
		if err := this.unmarshalField(&field, target); err != nil {
			return err
		}
	}
	return nil
}

// unmarshalField dispatches unmarshaling of a single struct field according to its reflected kind.
func (this *Config) unmarshalField(field *reflect.StructField, target reflect.Value) Error {
	switch {
	case this.isNestedStruct(field.Type):
		return this.unmarshalStructField(field.Name, target)
	case this.isNestedStructPointer(field.Type):
		return this.unmarshalStructPointerField(field.Name, target)
	case field.Type.Kind() == reflect.Slice:
		if this.isTextDecodableSlice(field.Type) && this.hasEffectiveStringValue(field.Name) {
			return this.unmarshalScalarField(field, target)
		}
		return this.unmarshalSliceField(field, target)
	case field.Type.Kind() == reflect.Map:
		if !this.isNestedMap(field.Type) && this.hasEffectiveStringValue(field.Name) {
			return this.unmarshalScalarField(field, target)
		}
		return this.unmarshalMapField(field, target)
	default:
		return this.unmarshalScalarField(field, target)
	}
}

// isTextDecodableSlice reports whether slice type t can decode from text via []byte or encoding.TextUnmarshaler.
func (this *Config) isTextDecodableSlice(t reflect.Type) bool {
	return t == reflect.TypeFor[[]byte]() || reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// hasEffectiveStringValue reports whether name exists in the active configuration (including an explicit null)
// and its effective value (accounting for any registered override) is a string.
func (this *Config) hasEffectiveStringValue(name string) bool {
	v, ok := this.getActiveValue(name)
	if !ok {
		return false
	}
	if _, hasOverride := this.getSegmentOverride(name); hasOverride {
		return true
	}
	return v != nil && reflect.TypeOf(v).Kind() == reflect.String
}

// unmarshalStructField unmarshals a nested configuration subtree into a struct field.
func (this *Config) unmarshalStructField(name string, target reflect.Value) Error {
	v, ok := this.getActiveValue(name)
	if !ok {
		return nil
	}
	entryMap, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return this.newSubConfigFromMap(name, entryMap).unmarshal(target.Addr().Interface())
}

// unmarshalStructPointerField allocates and unmarshals a nested configuration subtree into a pointer-to-struct field.
func (this *Config) unmarshalStructPointerField(name string, target reflect.Value) Error {
	v, ok := this.getActiveValue(name)
	if !ok || v == nil {
		return nil
	}
	entryMap, ok := v.(map[string]any)
	if !ok {
		return NewInvalidTypeKeyError(name, name)
	}
	ptr := reflect.New(target.Type().Elem())
	if err := this.newSubConfigFromMap(name, entryMap).unmarshal(ptr.Interface()); err != nil {
		return err
	}
	target.Set(ptr)
	return nil
}

// unmarshalSliceField unmarshals a configuration sequence into a slice of structs, maps, nested slices, or scalars.
func (this *Config) unmarshalSliceField(field *reflect.StructField, target reflect.Value) Error {
	key := field.Name
	raw, ok := this.getActiveValue(key)
	if !ok {
		return nil
	}
	vals, ok := raw.([]any)
	if !ok {
		return nil
	}

	sliceOverrides := this.buildSliceOverrideIndex(key)
	slice, err := this.unmarshalSliceValues(field.Type, vals, sliceOverrides)
	if err != nil {
		return err
	}
	target.Set(slice)
	return nil
}

// unmarshalSliceValues decodes a sequence of raw elements into sliceType using pre-indexed overrides.
func (this *Config) unmarshalSliceValues(sliceType reflect.Type, vals []any, sliceOverrides *sliceOverrideIndex) (reflect.Value, Error) {
	elemType := sliceType.Elem()
	slice := reflect.MakeSlice(sliceType, 0, len(vals))
	for i, v := range vals {
		if o, ok := sliceOverrides.elements[i]; ok {
			if this.isNestedMap(elemType) || this.isNestedStruct(elemType) || (elemType.Kind() == reflect.Slice && !this.isTextDecodableSlice(elemType)) {
				return reflect.Value{}, NewError(conversionErrorName, fmt.Sprintf("cannot convert value of type %T to %v", o.value, elemType))
			}
			v = o.value
		}
		switch {
		case elemType.Kind() == reflect.Struct && (this.isNestedStruct(elemType) || this.isMapValue(v)):
			elem, ok, err := this.unmarshalSliceStructElement(sliceOverrides, i, v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		case elemType.Kind() == reflect.Map && (this.isNestedMap(elemType) || this.isMapValue(v)):
			elem, ok, err := this.unmarshalSliceMapElement(sliceOverrides, i, v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		case this.shouldDecodeNestedSlice(elemType, v, sliceOverrides, i):
			elem, ok, err := this.unmarshalNestedSliceElement(sliceOverrides, i, v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if ok {
				slice = reflect.Append(slice, elem)
			}
		default:
			val, err := this.convertValue(v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			slice = reflect.Append(slice, val)
		}
	}
	return slice, nil
}

// shouldDecodeNestedSlice reports whether element v at index idx should be recursively
// decoded as a nested sequence rather than converted directly as a scalar or assignable row.
// Assignable typed rows keep the fast path unless they have descendant overrides to apply.
func (this *Config) shouldDecodeNestedSlice(elemType reflect.Type, v any, sliceOverrides *sliceOverrideIndex, idx int) bool {
	if elemType.Kind() != reflect.Slice {
		return false
	}
	if this.isSliceValue(v) {
		return true
	}
	if this.isAssignableTo(v, elemType) {
		return len(sliceOverrides.fields[idx]) > 0
	}
	return !this.isTextDecodableSlice(elemType)
}

// extractNestedSliceElements converts a nested []any or assignable typed slice into []any elements.
func (this *Config) extractNestedSliceElements(raw any, elemType reflect.Type) ([]any, bool) {
	if innerVals, ok := raw.([]any); ok {
		return innerVals, true
	}
	if !this.isAssignableTo(raw, elemType) {
		return nil, false
	}
	rv := reflect.ValueOf(raw)
	innerVals := make([]any, rv.Len())
	for i := range rv.Len() {
		innerVals[i] = rv.Index(i).Interface()
	}
	return innerVals, true
}

// unmarshalNestedSliceElement decodes a nested sequence element into elemType, applying
// descendant overrides scoped to outer index idx.
func (this *Config) unmarshalNestedSliceElement(sliceOverrides *sliceOverrideIndex, idx int, raw any, elemType reflect.Type) (reflect.Value, bool, Error) {
	innerVals, ok := this.extractNestedSliceElements(raw, elemType)
	if !ok {
		return reflect.Value{}, false, nil
	}
	s := this.newChildConfig()
	this.applySliceIndexOverrides(s, sliceOverrides, idx)
	innerOverrides := s.buildDirectSliceOverrideIndex()
	innerSlice, err := s.unmarshalSliceValues(elemType, innerVals, innerOverrides)
	if err != nil {
		return reflect.Value{}, false, err
	}
	return innerSlice, true, nil
}

// unmarshalSliceStructElement unmarshals a single map entry from a configuration slice into a struct element,
// supporting util.MapEntry shorthand and pre-indexed overrides.
func (this *Config) unmarshalSliceStructElement(sliceOverrides *sliceOverrideIndex, idx int, raw any, elemType reflect.Type) (reflect.Value, bool, Error) {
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
	if err := s.unmarshal(e.Interface()); err != nil {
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

	m, err := s.unmarshalMap(elemType)
	if err != nil {
		return reflect.Value{}, false, err
	}
	return m, true, nil
}

// unmarshalMapField extracts an object-shaped sub-configuration for a map field and populates the target map.
func (this *Config) unmarshalMapField(field *reflect.StructField, target reflect.Value) Error {
	v, ok := this.getActiveValue(field.Name)
	if !ok {
		return nil
	}
	entryMap, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	m, err := this.newSubConfigFromMap(field.Name, entryMap).unmarshalMap(field.Type)
	if err != nil {
		return err
	}
	target.Set(m)
	return nil
}

// unmarshalMap unmarshals this configuration's entries into a map of type mapType,
// dispatching according to the map's value type.
func (this *Config) unmarshalMap(mapType reflect.Type) (reflect.Value, Error) {
	elemType := mapType.Elem()
	switch {
	case this.isNestedStruct(elemType):
		return this.unmarshalMapStructValues(mapType)
	case elemType.Kind() == reflect.Pointer && elemType.Elem().Kind() == reflect.Struct:
		return this.unmarshalMapStructPointerValues(mapType)
	case elemType.Kind() == reflect.Map:
		return this.unmarshalNestedMapValues(mapType)
	default:
		return this.unmarshalMapScalarValues(mapType)
	}
}

// setMapEntry inserts val at kval into m after rejecting non-comparable and non-reflexive keys
// (e.g. structs containing slices or NaN) and verifying that no earlier source key converted to the same map key.
func (this *Config) setMapEntry(m reflect.Value, seen map[any]string, rawKey string, kval, val reflect.Value) Error {
	if !kval.Comparable() {
		return NewError(conversionErrorName, fmt.Sprintf("map key %q converts to non-comparable value", rawKey))
	}
	keyIface := kval.Interface()
	if !kval.Equal(reflect.ValueOf(keyIface)) {
		return NewError(conversionErrorName, fmt.Sprintf("map key %q converts to non-reflexive value %v", rawKey, keyIface))
	}
	if prev, exists := seen[keyIface]; exists {
		return NewError("configError", fmt.Sprintf("duplicate map key %v from source keys %q and %q", keyIface, prev, rawKey))
	}
	seen[keyIface] = rawKey
	m.SetMapIndex(kval, val)
	return nil
}

// unmarshalMapStructValues unmarshals each nested map entry into a struct value in mapType.
func (this *Config) unmarshalMapStructValues(mapType reflect.Type) (reflect.Value, Error) {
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
		if err := this.newSubConfigFromMap(k, entryMap).unmarshal(ptr.Interface()); err != nil {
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
func (this *Config) unmarshalMapStructPointerValues(mapType reflect.Type) (reflect.Value, Error) {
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
			if o, ok := this.getSegmentOverride(k); ok {
				v = o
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
			if err := this.newSubConfigFromMap(k, entryMap).unmarshal(ptr.Interface()); err != nil {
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
// For map value types implementing encoding.TextUnmarshaler, exact overrides and string entries
// decode via text conversion while object entries decode recursively.
func (this *Config) unmarshalNestedMapValues(mapType reflect.Type) (reflect.Value, Error) {
	m := reflect.MakeMapWithSize(mapType, this.config.Size())
	seen := make(map[any]string, this.config.Size())
	elemType := mapType.Elem()
	textDecodable := !this.isNestedMap(elemType)
	for k, v := range this.config.Iterator() {
		if textDecodable {
			if o, ok := this.getSegmentOverride(k); ok {
				v = o
			}
		}
		if entryMap, ok := v.(map[string]any); ok {
			kval, err := this.convertValue(k, mapType.Key())
			if err != nil {
				return reflect.Value{}, err
			}
			val, err := this.newSubConfigFromMap(k, entryMap).unmarshalMap(elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if err := this.setMapEntry(m, seen, k, kval, val); err != nil {
				return reflect.Value{}, err
			}
			continue
		}
		if textDecodable {
			if v == nil {
				continue
			}
			kval, err := this.convertValue(k, mapType.Key())
			if err != nil {
				return reflect.Value{}, err
			}
			val, err := this.convertValue(v, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			if err := this.setMapEntry(m, seen, k, kval, val); err != nil {
				return reflect.Value{}, err
			}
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
		if o, ok := this.getSegmentOverride(k); ok {
			v = o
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
func (this *Config) unmarshalScalarField(field *reflect.StructField, target reflect.Value) Error {
	v, ok := this.getActiveValue(field.Name)
	if !ok {
		return nil
	}
	if o, ok := this.getSegmentOverride(field.Name); ok {
		v = o
	} else if v == nil && field.Type.Kind() != reflect.Pointer {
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

// isSliceValue reports whether v is a configuration sequence slice.
func (this *Config) isSliceValue(v any) bool {
	_, ok := v.([]any)
	return ok
}

// isAssignableTo reports whether non-nil value v is directly assignable to t.
func (this *Config) isAssignableTo(v any, t reflect.Type) bool {
	return v != nil && reflect.TypeOf(v).AssignableTo(t)
}
