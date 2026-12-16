package core

import (
	"reflect"
	"unsafe"
)

// FindTypesImplementingInterface() will return a slice of reflect.Type of types (pointers of structs)
// that implements one or more interfaces.
//
// Only exported types are considered.
//
// Deprecated: Use [TypeCache.FindTypesImplementing] or [TypeCache.FindTypesImplementingInterface] instead.
func FindTypesImplementingInterface(iface reflect.Type, ifaces ...reflect.Type) []reflect.Type {
	return DefaultTypeCache.FindTypesImplementingInterface(iface, ifaces...)
}

// FindFieldWithAnnotation() will return the first field of a struct that is an anonymous interface
// and of type A.
//
// Contrary to [FindFieldForInterface], this search for a specific interface field,
// not one implementing that interface.
//
// It will return nil if no field can be found.
//
// Deprecated: Use [TypeCache.FindFieldWithAnnotation] or [TypeCache.Parse] instead.
func FindFieldWithAnnotation[A any](reflectType reflect.Type) *reflect.StructField {
	return DefaultTypeCache.FindFieldWithAnnotation[A](reflectType)
}

// FindFieldForInterface() will return the first field of a struct that is an anonymous interface,
// implementing interface I.
//
// It will return nil if no field can be found.
//
// Deprecated: Use [TypeCache.FindFieldForInterface] or [TypeCache.ParseForInterface] instead.
func FindFieldForInterface[I any](reflectType reflect.Type) *reflect.StructField {
	return DefaultTypeCache.FindFieldForInterface[I](reflectType)
}

// GetFieldFirstTag() will return the first tag value from a list of possible tags
// found on a struct field.
func GetFieldFirstTag(field *reflect.StructField, tags []string) string {
	if field == nil {
		return ""
	}
	for _, tag := range tags {
		if value, ok := field.Tag.Lookup(tag); ok {
			return value
		}
	}
	return ""
}

// UnprotectValue() let you get a new settable pointer to a [reflect.Value].
//
// It's main use if to let you write to a struct private field, like this framework do to inject
// [Beam] on private fields.
//
//nolint:gosec // Required
func UnprotectValue(value reflect.Value) reflect.Value {
	return reflect.NewAt(value.Type(), unsafe.Pointer(value.UnsafeAddr())).Elem()
}
