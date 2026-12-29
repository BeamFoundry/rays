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

// placeholderType is the zero-field shadow struct type used for nil pointers or empty
// cyclic slices and maps when no concrete element refines the shape at that depth.
var placeholderType = reflect.TypeFor[struct{}]()

// visitKey uniquely identifies a reference value on the active DFS stack by type, starting
// address, and slice length so struct pointers sharing an address with their first field
// and shorter prefix slice views sharing a backing array never collide.
type visitKey struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}

// fillKey uniquely identifies a materialized shadow reference value so shared DAG nodes
// are allocated once per target reflect.Type instead of expanded exponentially.
type fillKey struct {
	targetType reflect.Type
	ref        visitKey
}

// shadowShape describes the unified concrete shadow type structure derived from one or
// more runtime values of a cyclic Go type, preserving exact value-vs-pointer types across
// heterogeneous recursion depths in slices, maps, and same-typed sibling struct fields.
type shadowShape struct {
	staticType reflect.Type
	origType   reflect.Type
	elem       *shadowShape
	key        *shadowShape
	fields     []*shadowShape
	kind       reflect.Kind
}

// mergeShapes returns a unified shadowShape tree compatible with both a and b without
// mutating either input, preserving cached shapes used by shared DAG references.
func mergeShapes(a, b *shadowShape) *shadowShape {
	if a == nil {
		return b
	}
	if b == nil || a == b {
		return a
	}
	if a.staticType != nil {
		return a
	}
	switch a.kind {
	case reflect.Pointer, reflect.Slice:
		elem := mergeShapes(a.elem, b.elem)
		if elem == a.elem {
			return a
		}
		return &shadowShape{kind: a.kind, origType: a.origType, elem: elem}
	case reflect.Map:
		k := mergeShapes(a.key, b.key)
		e := mergeShapes(a.elem, b.elem)
		if k == a.key && e == a.elem {
			return a
		}
		return &shadowShape{kind: a.kind, origType: a.origType, key: k, elem: e}
	default:
		// Non-static shadow shapes only represent Pointer, Slice, Map, or Struct.
		changed := false
		fields := make([]*shadowShape, len(a.fields))
		for i := range a.fields {
			merged := mergeShapes(a.fields[i], b.fields[i])
			fields[i] = merged
			if merged != a.fields[i] {
				changed = true
			}
		}
		if !changed {
			return a
		}
		return &shadowShape{kind: a.kind, origType: a.origType, fields: fields}
	}
}

// proxyContext caches type-cycle checks, memoizes completed DAG shapes/types/values, and tracks
// active ancestor references while building validation shadow structs for a single validation pass.
type proxyContext struct {
	cyclicCache map[reflect.Type]bool
	active      map[visitKey]struct{}
	shapeCache  map[visitKey]*shadowShape
	typeCache   map[*shadowShape]reflect.Type
	fillCache   map[fillKey]reflect.Value
}

// newProxyContext constructs a fresh proxyContext for a single validation invocation.
func newProxyContext() *proxyContext {
	return &proxyContext{
		cyclicCache: map[reflect.Type]bool{},
		active:      map[visitKey]struct{}{},
		shapeCache:  map[visitKey]*shadowShape{},
		typeCache:   map[*shadowShape]reflect.Type{},
		fillCache:   map[fillKey]reflect.Value{},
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
// Self-referential and mutually recursive struct types are proxied into unified concrete shadow
// types derived from runtime values, returning a structured configError if a runtime reference
// cycle is encountered across pointers, slices, maps, or structs.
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

// proxyValue builds a shadow value for v. Acyclic types use the static proxyType path;
// cyclic types build a unified concrete shadowShape (rejecting runtime cycles with configError
// and reusing completed DAG nodes), materialize exact Go reflect.Types, and populate the shadow value.
func (this *proxyContext) proxyValue(v reflect.Value) (reflect.Value, Error) {
	if !this.isCyclic(v.Type()) {
		return this.proxyStaticValue(v), nil
	}
	shape, err := this.buildShape(v)
	if err != nil {
		return reflect.Value{}, err
	}
	targetType := this.materializeType(shape)
	return this.fillValue(v, shape, targetType), nil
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

// buildShape walks v to compute a unified shadowShape tree while detecting active runtime cycles
// and reusing completed reference shapes across shared DAG edges.
func (this *proxyContext) buildShape(v reflect.Value) (*shadowShape, Error) {
	t := v.Type()
	if !this.isCyclic(t) {
		return &shadowShape{staticType: proxyType(t)}, nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		return this.buildPointerShape(v)
	case reflect.Slice:
		return this.buildSliceShape(v)
	case reflect.Map:
		return this.buildMapShape(v)
	default:
		// isCyclic only returns true for Pointer, Slice, Map, and Struct.
		return this.buildStructShape(v)
	}
}

// buildPointerShape computes the shadowShape for a cyclic pointer, rejecting active pointer cycles
// and memoizing completed shapes for shared DAG targets.
func (this *proxyContext) buildPointerShape(v reflect.Value) (*shadowShape, Error) {
	shape := &shadowShape{kind: reflect.Pointer, origType: v.Type()}
	if v.IsNil() {
		return shape, nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if cached, ok := this.shapeCache[key]; ok {
		return cached, nil
	}
	if _, exists := this.active[key]; exists {
		return nil, NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	elemShape, err := this.buildShape(v.Elem())
	if err != nil {
		return nil, err
	}
	shape.elem = elemShape
	this.shapeCache[key] = shape
	return shape, nil
}

// buildStructShape computes the shadowShape for a cyclic struct across all its fields,
// unifying same-typed cyclic sibling fields so cross-field comparisons (such as eqfield
// and nefield) observe matching shadow types.
func (this *proxyContext) buildStructShape(v reflect.Value) (*shadowShape, Error) {
	if !v.CanAddr() {
		addrVal := reflect.New(v.Type())
		addrVal.Elem().Set(v)
		v = addrVal.Elem()
	}

	t := v.Type()
	numFields := t.NumField()
	fieldShapes := make([]*shadowShape, numFields)
	var byType map[reflect.Type]*shadowShape
	for i := range numFields {
		f := t.Field(i)
		fieldVal := v.Field(i)
		if !f.IsExported() {
			fieldVal = UnprotectValue(fieldVal)
		}
		fs, err := this.buildShape(fieldVal)
		if err != nil {
			return nil, err
		}
		fieldShapes[i] = fs
		if fs.staticType == nil {
			if byType == nil {
				byType = map[reflect.Type]*shadowShape{}
			}
			byType[f.Type] = mergeShapes(byType[f.Type], fs)
		}
	}
	for i, fs := range fieldShapes {
		if fs.staticType == nil {
			fieldShapes[i] = byType[t.Field(i).Type]
		}
	}
	return &shadowShape{kind: reflect.Struct, origType: t, fields: fieldShapes}, nil
}

// buildSliceShape computes the unified shadowShape across all elements of a cyclic slice,
// keying active cycle checks and shape memoization on type, starting pointer, and slice length
// so prefix views sharing a backing array are not mistaken for cycles.
func (this *proxyContext) buildSliceShape(v reflect.Value) (*shadowShape, Error) {
	shape := &shadowShape{kind: reflect.Slice, origType: v.Type()}
	if v.IsNil() || v.Len() == 0 {
		return shape, nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer(), length: v.Len()}
	if cached, ok := this.shapeCache[key]; ok {
		return cached, nil
	}
	if _, exists := this.active[key]; exists {
		return nil, NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	var elemShape *shadowShape
	for i := range v.Len() {
		es, err := this.buildShape(v.Index(i))
		if err != nil {
			return nil, err
		}
		elemShape = mergeShapes(elemShape, es)
	}
	shape.elem = elemShape
	this.shapeCache[key] = shape
	return shape, nil
}

// buildMapShape computes the unified shadowShape across all keys and values of a cyclic map,
// rejecting active map cycles and memoizing completed shapes for shared maps.
func (this *proxyContext) buildMapShape(v reflect.Value) (*shadowShape, Error) {
	shape := &shadowShape{kind: reflect.Map, origType: v.Type()}
	if v.IsNil() || v.Len() == 0 {
		return shape, nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if cached, ok := this.shapeCache[key]; ok {
		return cached, nil
	}
	if _, exists := this.active[key]; exists {
		return nil, NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	var keyShape, elemShape *shadowShape
	iter := v.MapRange()
	for iter.Next() {
		ks, err := this.buildShape(iter.Key())
		if err != nil {
			return nil, err
		}
		es, err := this.buildShape(iter.Value())
		if err != nil {
			return nil, err
		}
		keyShape = mergeShapes(keyShape, ks)
		elemShape = mergeShapes(elemShape, es)
	}
	shape.key = keyShape
	shape.elem = elemShape
	this.shapeCache[key] = shape
	return shape, nil
}

// materializeMapSideType resolves the shadow reflect.Type for a map key or value side when
// no entries populated its shape, using static proxyType for acyclic sides and placeholderType otherwise.
func (this *proxyContext) materializeMapSideType(side *shadowShape, origSide reflect.Type) reflect.Type {
	if side != nil {
		return this.materializeType(side)
	}
	if this.isCyclic(origSide) {
		return placeholderType
	}
	return proxyType(origSide)
}

// materializeType converts a unified shadowShape into a concrete Go reflect.Type,
// caching results by shape pointer to avoid re-materializing shared DAG subgraphs.
func (this *proxyContext) materializeType(s *shadowShape) reflect.Type {
	if s == nil {
		return placeholderType
	}
	if s.staticType != nil {
		return s.staticType
	}
	if cached, ok := this.typeCache[s]; ok {
		return cached
	}
	var materialized reflect.Type
	switch s.kind {
	case reflect.Pointer:
		materialized = reflect.PointerTo(this.materializeType(s.elem))
	case reflect.Slice:
		materialized = reflect.SliceOf(this.materializeType(s.elem))
	case reflect.Map:
		kt := this.materializeMapSideType(s.key, s.origType.Key())
		et := this.materializeMapSideType(s.elem, s.origType.Elem())
		materialized = reflect.MapOf(kt, et)
	default:
		// Non-static shadow shapes only represent Pointer, Slice, Map, or Struct.
		fields := make([]reflect.StructField, len(s.fields))
		for i := range s.fields {
			f := s.origType.Field(i)
			fields[i] = shadowStructField(&f, this.materializeType(s.fields[i]))
		}
		materialized = reflect.StructOf(fields)
	}
	this.typeCache[s] = materialized
	return materialized
}

// fillValue populates a newly constructed shadow value of type targetType from runtime value v
// according to the unified shape computed by buildShape, memoizing shared reference values
// per targetType so DAGs are populated in linear time relative to unique objects.
func (this *proxyContext) fillValue(v reflect.Value, s *shadowShape, targetType reflect.Type) reflect.Value {
	if s.staticType != nil {
		return this.proxyStaticValue(v)
	}
	switch s.kind {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		fk := fillKey{targetType: targetType, ref: visitKey{typ: v.Type(), ptr: v.Pointer()}}
		if cached, ok := this.fillCache[fk]; ok {
			return cached
		}
		elem := this.fillValue(v.Elem(), s.elem, targetType.Elem())
		ptr := reflect.New(targetType.Elem())
		ptr.Elem().Set(elem)
		this.fillCache[fk] = ptr
		return ptr

	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		if v.Len() == 0 {
			return reflect.MakeSlice(targetType, 0, v.Cap())
		}
		fk := fillKey{targetType: targetType, ref: visitKey{typ: v.Type(), ptr: v.Pointer(), length: v.Len()}}
		if cached, ok := this.fillCache[fk]; ok {
			return cached
		}
		pval := reflect.MakeSlice(targetType, v.Len(), v.Cap())
		for i := range v.Len() {
			pval.Index(i).Set(this.fillValue(v.Index(i), s.elem, targetType.Elem()))
		}
		this.fillCache[fk] = pval
		return pval

	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		if v.Len() == 0 {
			return reflect.MakeMap(targetType)
		}
		fk := fillKey{targetType: targetType, ref: visitKey{typ: v.Type(), ptr: v.Pointer()}}
		if cached, ok := this.fillCache[fk]; ok {
			return cached
		}
		pval := reflect.MakeMap(targetType)
		iter := v.MapRange()
		for iter.Next() {
			pk := this.fillValue(iter.Key(), s.key, targetType.Key())
			pv := this.fillValue(iter.Value(), s.elem, targetType.Elem())
			pval.SetMapIndex(pk, pv)
		}
		this.fillCache[fk] = pval
		return pval

	default:
		// Non-static shadow shapes only represent Pointer, Slice, Map, or Struct.
		if !v.CanAddr() {
			addrVal := reflect.New(v.Type())
			addrVal.Elem().Set(v)
			v = addrVal.Elem()
		}
		pval := reflect.New(targetType).Elem()
		for i := range s.fields {
			f := v.Type().Field(i)
			fieldVal := v.Field(i)
			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}
			pval.Field(i).Set(this.fillValue(fieldVal, s.fields[i], targetType.Field(i).Type))
		}
		return pval
	}
}
