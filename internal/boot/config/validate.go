package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/locales/en"
	"github.com/go-playground/validator/v10"
	entranslations "github.com/go-playground/validator/v10/translations/en"
)

// nilCyclicPointerType is the shadow type used for nil pointers whose target type participates
// in a type cycle, preserving nil-pointer validation semantics without recursive reflect types.
var nilCyclicPointerType = reflect.TypeFor[*struct{}]()

// anySliceType is the shadow type used for slices whose element type participates in a type cycle,
// allowing elements at heterogeneous recursion depths to coexist in the same slice.
var anySliceType = reflect.TypeFor[[]any]()

// anyType is the shadow key or value type used for map sides whose type participates in a type cycle.
var anyType = reflect.TypeFor[any]()

// visitKey uniquely identifies a reference value on the active DFS stack by type and pointer
// address so a struct pointer and a pointer to its first field never collide.
type visitKey struct {
	typ reflect.Type
	ptr uintptr
}

// proxyContext caches type-cycle checks and tracks active ancestor references while
// building validation shadow structs for a single validation pass.
type proxyContext struct {
	cyclicCache map[reflect.Type]bool
	active      map[visitKey]struct{}
}

// newProxyContext constructs a fresh proxyContext for a single validation invocation.
func newProxyContext() *proxyContext {
	return &proxyContext{
		cyclicCache: map[reflect.Type]bool{},
		active:      map[visitKey]struct{}{},
	}
}

// isCyclic reports whether t is part of or can reach a type cycle across pointers, slices, maps, or structs.
func (this *proxyContext) isCyclic(t reflect.Type) bool {
	if cyclic, ok := this.cyclicCache[t]; ok {
		return cyclic
	}
	return this.detectTypeCycle(t, map[reflect.Type]bool{})
}

// detectTypeCycle performs a DFS over t's reachable types, recording active ancestors in visiting
// and memoizing reachability results in cyclicCache.
func (this *proxyContext) detectTypeCycle(t reflect.Type, visiting map[reflect.Type]bool) bool {
	if cyclic, ok := this.cyclicCache[t]; ok {
		return cyclic
	}
	if visiting[t] {
		return true
	}
	visiting[t] = true
	defer delete(visiting, t)

	cyclic := false
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice:
		cyclic = this.detectTypeCycle(t.Elem(), visiting)
	case reflect.Map:
		cyclic = this.detectTypeCycle(t.Key(), visiting) || this.detectTypeCycle(t.Elem(), visiting)
	case reflect.Struct:
		for f := range t.Fields() {
			if this.detectTypeCycle(f.Type, visiting) {
				cyclic = true
				break
			}
		}
	default:
		cyclic = false
	}
	this.cyclicCache[t] = cyclic
	return cyclic
}

// configValidator manages the localized MessageSourceValidator shared across a Config and its children,
// and dynamically proxies unexported struct fields to exported shadow structs for validation.
type configValidator struct {
	validator i18n.MessageSourceValidator
	mu        sync.Mutex
}

// newConfigValidator constructs a configValidator initialized with the default English validator.
func newConfigValidator() *configValidator {
	v := &configValidator{}
	v.initDefault()
	return v
}

// initDefault initializes the default English MessageSourceValidator,
// configuring tag name resolution to report original unexported field names.
func (this *configValidator) initDefault() {
	defaultLocale := en.New()
	holder := i18n.DefaultLocaleContextHolder{}.New(defaultLocale)
	messageSource := i18n.DefaultMessageSource{}.New(defaultLocale)
	messageSource.Validator().RegisterTagNameFunc(func(field reflect.StructField) string {
		if cfg, ok := field.Tag.Lookup("config"); ok && cfg != "" {
			return cfg
		}
		if private, ok := field.Tag.Lookup("private"); ok && private != "" {
			return private
		}
		if tag := GetFieldFirstTag(&field, []string{"json", "form", "xml", "field"}); tag != "" {
			return tag
		}
		return utils.LowerCamelCase(field.Name)
	})
	//nolint:errcheck // Built-in English validator translations cannot fail on a valid translator
	_ = messageSource.DefaultMessageBundle().LoadValidationTranslation(entranslations.RegisterDefaultTranslations)
	this.validator = i18n.DefaultMessageSourceValidator{}.New(holder, messageSource)
}

// set replaces the active MessageSourceValidator if non-nil.
func (this *configValidator) set(v i18n.MessageSourceValidator) {
	if v != nil {
		this.mu.Lock()
		defer this.mu.Unlock()
		this.validator = v
	}
}

// get returns the active MessageSourceValidator instance.
func (this *configValidator) get() i18n.MessageSourceValidator {
	this.mu.Lock()
	defer this.mu.Unlock()
	return this.validator
}

// translateValidationErrors translates each validation failure via v, preserving simple field keys
// when unambiguous and falling back to the relative config path when multiple fields share the same leaf name.
func translateValidationErrors(v i18n.MessageSourceValidator, valErrs validator.ValidationErrors) validator.ValidationErrorsTranslations {
	counts := make(map[string]int, len(valErrs))
	for _, fe := range valErrs {
		counts[fe.Field()]++
	}

	translations := make(validator.ValidationErrorsTranslations, len(valErrs))
	for _, fe := range valErrs {
		field := fe.Field()
		key := field
		if counts[field] > 1 {
			if _, rel, ok := strings.Cut(fe.Namespace(), "."); ok {
				key = rel
			}
		}
		single := v.TranslateValidationErrors(validator.ValidationErrors{fe})
		msg := single[field]
		if existing, exists := translations[key]; exists {
			translations[key] = existing + "; " + msg
		} else {
			translations[key] = msg
		}
	}
	return translations
}

// shadowStructField constructs an exported shadow field for f using fieldType while preserving
// its validation tags and recording the original field name under the private tag.
func shadowStructField(f *reflect.StructField, fieldType reflect.Type) reflect.StructField {
	exportName := strings.ToUpper(f.Name[:1]) + f.Name[1:]
	tag := string(f.Tag)
	if tag != "" {
		tag += " "
	}
	tag += `private:"` + f.Name + `"`
	return reflect.StructField{
		Name: exportName,
		Type: fieldType,
		Tag:  reflect.StructTag(tag),
	}
}

// validateExported validates an exported struct (or pointer to an exported struct) directly
// using the configured MessageSourceValidator and returns a localized ValidationError on failure.
func (this *configValidator) validateExported(obj any) Error {
	if obj != nil {
		if val := reflect.ValueOf(obj); val.Kind() == reflect.Struct {
			ptr := reflect.New(val.Type())
			ptr.Elem().Set(val)
			obj = ptr.Interface()
		}
	}
	v := this.get()
	if err := v.Validate(obj); err != nil {
		if valErrs, ok := errors.AsType[validator.ValidationErrors](err); ok {
			return NewValidationError(err, translateValidationErrors(v, valErrs))
		}
		return NewErrorFrom(err)
	}
	return nil
}

// validate validates struct fields on obj using the configured MessageSourceValidator,
// dynamically proxying unexported fields to shadow exported fields while preserving validation tags.
// Self-referential and mutually recursive struct types are proxied in a value-driven manner,
// returning a structured configError if an actual runtime reference cycle is encountered.
func (this *configValidator) validate(obj any) Error {
	val := reflect.ValueOf(obj)

	// 1. Extract the original struct name
	origType := val.Elem().Type()
	rootName, _, _ := strings.Cut(origType.Name(), "[")
	// Ensure the wrapper field is exported
	rootName = strings.ToUpper(rootName[:1]) + rootName[1:]

	// 2. Generate the deep proxy of the original struct
	ctx := newProxyContext()
	proxiedValPtr, proxyErr := ctx.proxyValue(val)
	if proxyErr != nil {
		return proxyErr
	}
	proxiedVal := proxiedValPtr.Elem()

	// 3. Construct the outer wrapper struct type
	wrapperField := reflect.StructField{
		Name: rootName,
		Type: proxiedVal.Type(),
	}
	wrapperType := reflect.StructOf([]reflect.StructField{wrapperField})

	// 4. Instantiate the wrapper and inject our proxied struct into it
	wrapperVal := reflect.New(wrapperType).Elem()
	wrapperVal.Field(0).Set(proxiedVal)

	// 5. Pass a pointer to our fully-exported anonymous shadow struct to the MessageSourceValidator.
	v := this.get()
	if err := v.Validate(wrapperVal.Addr().Interface()); err != nil {
		if valErrs, ok := errors.AsType[validator.ValidationErrors](err); ok {
			return NewValidationError(err, translateValidationErrors(v, valErrs))
		}
		return NewErrorFrom(err)
	}
	return nil
}

// proxyType recursively generates a new reflect.Type where all struct fields are capitalized.
// Callers must only invoke proxyType on acyclic types.
func proxyType(t reflect.Type) reflect.Type {
	switch t.Kind() {
	case reflect.Pointer:
		return reflect.PointerTo(proxyType(t.Elem()))
	case reflect.Slice:
		return reflect.SliceOf(proxyType(t.Elem()))
	case reflect.Map:
		return reflect.MapOf(proxyType(t.Key()), proxyType(t.Elem()))
	case reflect.Struct:
		fields := make([]reflect.StructField, 0, t.NumField())
		for f := range t.Fields() {
			fields = append(fields, shadowStructField(&f, proxyType(f.Type)))
		}
		return reflect.StructOf(fields)
	default:
		return t
	}
}

// proxyValue recursively builds a shadow value for v. Acyclic types use the static proxyType path;
// types that participate in or reach a type cycle are proxied from their concrete runtime values
// while tracking active ancestor references to reject runtime cycles with a configError.
func (this *proxyContext) proxyValue(v reflect.Value) (reflect.Value, Error) {
	if !this.isCyclic(v.Type()) {
		return this.proxyStaticValue(v), nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		return this.proxyCyclicPointer(v)
	case reflect.Slice:
		return this.proxyCyclicSlice(v)
	case reflect.Map:
		return this.proxyCyclicMap(v)
	default:
		// isCyclic only returns true for Pointer, Slice, Map, and Struct.
		return this.proxyCyclicStruct(v)
	}
}

// proxyStaticValue recursively builds a shadow value for an acyclic type using static proxyType.
func (this *proxyContext) proxyStaticValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(proxyType(v.Type()))
		}
		elem := this.proxyStaticValue(v.Elem())
		ptr := reflect.New(elem.Type())
		ptr.Elem().Set(elem)
		return ptr

	case reflect.Struct:
		if !v.CanAddr() {
			addrVal := reflect.New(v.Type())
			addrVal.Elem().Set(v)
			v = addrVal.Elem()
		}

		t := v.Type()
		pt := proxyType(t)
		pval := reflect.New(pt).Elem()

		for i := range t.NumField() {
			f := t.Field(i)
			fieldVal := v.Field(i)
			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}
			pval.Field(i).Set(this.proxyStaticValue(fieldVal))
		}
		return pval

	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(proxyType(v.Type()))
		}
		pt := proxyType(v.Type())
		pval := reflect.MakeSlice(pt, v.Len(), v.Cap())
		for i := range v.Len() {
			pval.Index(i).Set(this.proxyStaticValue(v.Index(i)))
		}
		return pval

	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(proxyType(v.Type()))
		}
		pt := proxyType(v.Type())
		pval := reflect.MakeMap(pt)
		iter := v.MapRange()
		for iter.Next() {
			pval.SetMapIndex(this.proxyStaticValue(iter.Key()), this.proxyStaticValue(iter.Value()))
		}
		return pval

	default:
		return v
	}
}

// proxyCyclicPointer proxies a pointer whose type is cyclic, returning a typed nil pointer when
// nil and rejecting active ancestor pointer cycles with a configError.
func (this *proxyContext) proxyCyclicPointer(v reflect.Value) (reflect.Value, Error) {
	if v.IsNil() {
		return reflect.Zero(nilCyclicPointerType), nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return reflect.Value{}, NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	elem, err := this.proxyValue(v.Elem())
	if err != nil {
		return reflect.Value{}, err
	}
	ptr := reflect.New(elem.Type())
	ptr.Elem().Set(elem)
	return ptr, nil
}

// proxyCyclicStruct proxies a struct whose type is cyclic by constructing a shadow struct from
// the concrete proxied types of its runtime field values.
func (this *proxyContext) proxyCyclicStruct(v reflect.Value) (reflect.Value, Error) {
	if !v.CanAddr() {
		addrVal := reflect.New(v.Type())
		addrVal.Elem().Set(v)
		v = addrVal.Elem()
	}

	t := v.Type()
	numFields := t.NumField()
	fields := make([]reflect.StructField, numFields)
	proxiedVals := make([]reflect.Value, numFields)
	for i := range numFields {
		f := t.Field(i)
		fieldVal := v.Field(i)
		if !f.IsExported() {
			fieldVal = UnprotectValue(fieldVal)
		}
		pv, err := this.proxyValue(fieldVal)
		if err != nil {
			return reflect.Value{}, err
		}
		proxiedVals[i] = pv
		fields[i] = shadowStructField(&f, pv.Type())
	}

	pt := reflect.StructOf(fields)
	pval := reflect.New(pt).Elem()
	for i, pv := range proxiedVals {
		pval.Field(i).Set(pv)
	}
	return pval, nil
}

// proxyCyclicSlice proxies a slice whose element type is cyclic into []any so elements at
// differing recursion depths share a single slice, rejecting active slice cycles with a configError.
func (this *proxyContext) proxyCyclicSlice(v reflect.Value) (reflect.Value, Error) {
	if v.IsNil() {
		return reflect.Zero(anySliceType), nil
	}
	pval := reflect.MakeSlice(anySliceType, v.Len(), v.Cap())
	if v.Len() == 0 {
		return pval, nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return reflect.Value{}, NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	for i := range v.Len() {
		elem, err := this.proxyValue(v.Index(i))
		if err != nil {
			return reflect.Value{}, err
		}
		pval.Index(i).Set(elem)
	}
	return pval, nil
}

// proxyCyclicMap proxies a map whose key or value type is cyclic, using any for cyclic sides and
// static proxyType for acyclic sides, while rejecting active map cycles with a configError.
func (this *proxyContext) proxyCyclicMap(v reflect.Value) (reflect.Value, Error) {
	keyType := v.Type().Key()
	if this.isCyclic(keyType) {
		keyType = anyType
	} else {
		keyType = proxyType(keyType)
	}
	elemType := v.Type().Elem()
	if this.isCyclic(elemType) {
		elemType = anyType
	} else {
		elemType = proxyType(elemType)
	}
	mapType := reflect.MapOf(keyType, elemType)
	if v.IsNil() {
		return reflect.Zero(mapType), nil
	}
	pval := reflect.MakeMap(mapType)
	if v.Len() == 0 {
		return pval, nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return reflect.Value{}, NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	iter := v.MapRange()
	for iter.Next() {
		pk, err := this.proxyValue(iter.Key())
		if err != nil {
			return reflect.Value{}, err
		}
		pv, err := this.proxyValue(iter.Value())
		if err != nil {
			return reflect.Value{}, err
		}
		pval.SetMapIndex(pk, pv)
	}
	return pval, nil
}
