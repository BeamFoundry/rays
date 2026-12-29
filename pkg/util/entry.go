package util

import (
	"reflect"

	. "github.com/BeamFoundry/rays/pkg/core"
)

// MapEntry is the default [KeyValueEntry] implementation.
type MapEntry[K comparable, V any] struct {
	key   K
	value V
}

var _ KeyValueEntry[string, string] = (*MapEntry[string, string])(nil)

// NewMapEntry constructs a new [MapEntry] initialized with the provided key and value.
func NewMapEntry[K comparable, V any](key K, value V) *MapEntry[K, V] {
	return &MapEntry[K, V]{
		key:   key,
		value: value,
	}
}

// KeyType() implements [MapEntry.KeyType].
//
// It returns the [reflect.Type] of K.
func (this *MapEntry[K, V]) KeyType() reflect.Type {
	return reflect.TypeFor[K]()
}

// ValueType() implements [MapEntry.ValueType].
//
// It returns the [reflect.Type] of V.
func (this *MapEntry[K, V]) ValueType() reflect.Type {
	return reflect.TypeFor[V]()
}

// Key() implements [MapEntry.Key].
//
// It returns the key corresponding to this entry.
func (this *MapEntry[K, V]) Key() K {
	return this.key
}

// Value() implements [MapEntry.Value].
//
// It returns the value corresponding to this entry.
func (this *MapEntry[K, V]) Value() V {
	return this.value
}

// SetValue() implements [MapEntry.SetValue].
//
// It replaces the value corresponding to this entry with the specified value.
func (this *MapEntry[K, V]) SetValue(value V) {
	this.value = value
}

// Equals() implements [MapEntry.Equals].
//
// It compares the specified object with this entry for equality using [reflect.DeepEqual].
func (this *MapEntry[K, V]) Equals(value V) bool {
	return reflect.DeepEqual(this.value, value)
}
