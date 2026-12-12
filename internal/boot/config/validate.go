package config

import (
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/validator/v10"
)

// initValidator initializes the go-playground validator instance on this Config,
// configuring tag name resolution to report original unexported field names.
func (this *Config) initValidator() {
	this.validator = validator.New()
	this.validator.RegisterTagNameFunc(func(field reflect.StructField) string {
		if private, ok := field.Tag.Lookup("private"); ok {
			return private
		}
		return field.Name
	})
}

// getValidator returns this Config's validator instance, lazily initializing it on a zero-value Config
// while keeping constructed configs and child configs sharing their pre-initialized validator.
func (this *Config) getValidator() *validator.Validate {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.validator == nil {
		this.initValidator()
	}
	return this.validator
}

// validate validates struct fields on obj using go-playground/validator, dynamically
// proxying unexported fields to shadow exported fields while preserving validation tags.
func (this *Config) validate(obj any) Error {
	val := reflect.ValueOf(obj)

	// 1. Extract the original struct name
	origType := val.Elem().Type()
	rootName, _, _ := strings.Cut(origType.Name(), "[")
	// Ensure the wrapper field is exported
	rootName = this.exportFieldName(rootName)

	// 2. Generate the deep proxy of the original struct
	proxiedValPtr := this.proxyValue(val)
	proxiedVal := proxiedValPtr.Elem()

	// 3. Construct the outer wrapper struct type
	wrapperField := reflect.StructField{
		Name: rootName,
		Type: proxiedVal.Type(),
		// We don't need any tags here; the validator automatically steps into exported struct fields
	}
	wrapperType := reflect.StructOf([]reflect.StructField{wrapperField})

	// 4. Instantiate the wrapper and inject our proxied struct into it
	wrapperVal := reflect.New(wrapperType).Elem()
	wrapperVal.Field(0).Set(proxiedVal)

	// 5. Pass our fully-exported shadow struct to the validator!
	if err := this.getValidator().Struct(wrapperVal.Interface()); err != nil {
		return NewErrorFrom(err)
	}
	return nil
}

// exportFieldName returns a valid exported Go identifier derived from name,
// defaulting to "Root" when empty and prefixing with "X" when uppercasing the leading
// rune does not yield an uppercase letter (e.g. underscore-prefixed identifiers like "_limit").
func (this *Config) exportFieldName(name string) string {
	if name == "" {
		return "Root"
	}
	r, size := utf8.DecodeRuneInString(name)
	upper := unicode.ToUpper(r)
	if !unicode.IsUpper(upper) {
		return "X" + name
	}
	return string(upper) + name[size:]
}

// uniqueExportFieldName returns a valid exported Go identifier derived from name
// that does not collide with any field name already present in used.
func (this *Config) uniqueExportFieldName(name string, used map[string]struct{}) string {
	base := this.exportFieldName(name)
	candidate := base
	for i := 1; ; i++ {
		if _, exists := used[candidate]; !exists {
			used[candidate] = struct{}{}
			return candidate
		}
		candidate = base + "_" + strconv.Itoa(i)
	}
}

// proxyType recursively generates a new reflect.Type where all struct fields are capitalized.
func (this *Config) proxyType(t reflect.Type) reflect.Type {
	switch t.Kind() {
	case reflect.Pointer:
		return reflect.PointerTo(this.proxyType(t.Elem()))
	case reflect.Slice:
		return reflect.SliceOf(this.proxyType(t.Elem()))
	case reflect.Map:
		return reflect.MapOf(this.proxyType(t.Key()), this.proxyType(t.Elem()))
	case reflect.Struct:
		var fields []reflect.StructField
		used := make(map[string]struct{}, t.NumField())
		// Reserve all existing exported field names first so private fields can never
		// hijack an exported field's name or redirect cross-field validation references.
		for f := range t.Fields() {
			if f.IsExported() {
				used[f.Name] = struct{}{}
			}
		}
		for f := range t.Fields() {
			exportName := f.Name
			if !f.IsExported() {
				exportName = this.uniqueExportFieldName(f.Name, used)
			}
			tag := string(f.Tag)
			if tag != "" {
				tag += " "
			}
			tag = tag + `private:"` + f.Name + `"`
			fields = append(fields, reflect.StructField{
				Name: exportName,
				Type: this.proxyType(f.Type),
				Tag:  reflect.StructTag(tag), // Preserve validation tags
			})
		}
		return reflect.StructOf(fields)
	default:
		return t
	}
}

// proxyValue recursively traverses the data, extracts private fields using unsafe,
// and populates the new dynamically generated shadow types.
func (this *Config) proxyValue(v reflect.Value) reflect.Value {
	//nolint:gocritic // Untestable for now
	/*
		if !v.IsValid() {
			return v
		}
	*/

	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(this.proxyType(v.Type()))
		}
		elem := this.proxyValue(v.Elem())
		ptr := reflect.New(elem.Type())
		ptr.Elem().Set(elem)
		return ptr

	case reflect.Struct:
		if !v.CanAddr() {
			addrVal := reflect.New(v.Type())
			addrVal.Elem().Set(v) // .Set() safely copies private fields in Go!
			v = addrVal.Elem()
		}

		t := v.Type()
		pt := this.proxyType(t)
		pval := reflect.New(pt).Elem()

		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			fieldVal := v.Field(i)

			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}

			// Recursively proxy the extracted field
			pval.Field(i).Set(this.proxyValue(fieldVal))
		}
		return pval

	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(this.proxyType(v.Type()))
		}
		pt := this.proxyType(v.Type())
		pval := reflect.MakeSlice(pt, v.Len(), v.Cap())
		for i := 0; i < v.Len(); i++ {
			pval.Index(i).Set(this.proxyValue(v.Index(i)))
		}
		return pval

	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(this.proxyType(v.Type()))
		}
		pt := this.proxyType(v.Type())
		pval := reflect.MakeMap(pt)
		iter := v.MapRange()
		for iter.Next() {
			// Proxy both keys and values recursively
			pval.SetMapIndex(this.proxyValue(iter.Key()), this.proxyValue(iter.Value()))
		}
		return pval

	default:
		// Base case: primitives (strings, ints, etc.)
		return v
	}
}
