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

// placeholderType is the zero-field shadow struct type used at the depth-1 boundary of
// leaf shadow types so cyclic reflect.Types always have O(1) size.
var placeholderType = reflect.TypeFor[struct{}]()

// visitKey uniquely identifies a reference value on the active DFS stack or completed set
// by type, starting address, and slice length so struct pointers sharing an address with
// their first field and shorter prefix slice views sharing a backing array never collide.
type visitKey struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}

// fieldValidationIssue pairs a validator.FieldError with its full relative namespace path
// across independently validated cyclic struct nodes.
type fieldValidationIssue struct {
	fe        validator.FieldError
	namespace string
}

// proxyContext caches type-cycle checks, builds O(1) shallow and leaf shadow types per original
// Go type, tracks active ancestor references for cycle detection, and skips already-validated
// DAG nodes during cyclic validation.
type proxyContext struct {
	cyclicCache  map[reflect.Type]bool
	shallowCache map[reflect.Type]reflect.Type
	leafCache    map[reflect.Type]reflect.Type
	noTagCache   map[reflect.Type]reflect.Type
	active       map[visitKey]struct{}
	completed    map[visitKey]struct{}
	issues       []fieldValidationIssue
}

// newProxyContext constructs a fresh proxyContext for a single validation invocation.
func newProxyContext() *proxyContext {
	return &proxyContext{
		cyclicCache:  map[reflect.Type]bool{},
		shallowCache: map[reflect.Type]reflect.Type{},
		leafCache:    map[reflect.Type]reflect.Type{},
		noTagCache:   map[reflect.Type]reflect.Type{},
		active:       map[visitKey]struct{}{},
		completed:    map[visitKey]struct{}{},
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
	issues := make([]fieldValidationIssue, 0, len(valErrs))
	for _, fe := range valErrs {
		issues = append(issues, fieldValidationIssue{fe: fe, namespace: fe.Namespace()})
	}
	return translateValidationIssues(v, issues)
}

// translateValidationIssues translates a slice of collected field validation issues via v,
// using the simple field name when unambiguous and the relative namespace path on collisions.
func translateValidationIssues(v i18n.MessageSourceValidator, issues []fieldValidationIssue) validator.ValidationErrorsTranslations {
	counts := make(map[string]int, len(issues))
	for _, issue := range issues {
		counts[issue.fe.Field()]++
	}

	translations := make(validator.ValidationErrorsTranslations, len(issues))
	for _, issue := range issues {
		field := issue.fe.Field()
		key := field
		if counts[field] > 1 {
			if _, rel, ok := strings.Cut(issue.namespace, "."); ok {
				key = rel
			}
		}
		single := v.TranslateValidationErrors(validator.ValidationErrors{issue.fe})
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

// stripValidateTag returns a copy of tag with any "validate" key removed.
func stripValidateTag(tag reflect.StructTag) reflect.StructTag {
	raw := string(tag)
	before, rest, ok := strings.Cut(raw, `validate:"`)
	if !ok {
		return tag
	}
	_, after, _ := strings.Cut(rest, `"`)
	return reflect.StructTag(strings.TrimSpace(before) + " " + strings.TrimSpace(after))
}

// hasDiveOmitEmpty reports whether a validate struct tag includes "dive" followed by "omitempty".
func hasDiveOmitEmpty(tag string) bool {
	_, after, ok := strings.Cut(tag, "dive")
	if !ok {
		return false
	}
	for part := range strings.SplitSeq(after, ",") {
		if part == "omitempty" {
			return true
		}
	}
	return false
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
// Acyclic types use the static proxyType path; self-referential and mutually recursive struct
// types are validated node-by-node with O(1) shallow and leaf shadow types, rejecting runtime
// reference cycles across pointers, slices, maps, or structs with a structured configError.
func (this *configValidator) validate(obj any) Error {
	val := reflect.ValueOf(obj)
	origType := val.Elem().Type()
	rootName, _, _ := strings.Cut(origType.Name(), "[")
	rootName = strings.ToUpper(rootName[:1]) + rootName[1:]

	ctx := newProxyContext()
	v := this.get()
	if !ctx.isCyclic(val.Type()) {
		proxiedVal := ctx.proxyStaticValue(val).Elem()
		return runWrappedValidation(v, rootName, proxiedVal)
	}

	if err := ctx.walkCyclic(v, val, rootName, walkOptions{}); err != nil {
		return err
	}
	if len(ctx.issues) > 0 {
		var firstErr error = ctx.issues[0].fe
		return NewValidationError(firstErr, translateValidationIssues(v, ctx.issues))
	}
	return nil
}

// runWrappedValidation wraps proxiedVal in an anonymous exported struct named rootName
// and validates it using v.
func runWrappedValidation(v i18n.MessageSourceValidator, rootName string, proxiedVal reflect.Value) Error {
	wrapperField := reflect.StructField{
		Name: rootName,
		Type: proxiedVal.Type(),
	}
	wrapperType := reflect.StructOf([]reflect.StructField{wrapperField})
	wrapperVal := reflect.New(wrapperType).Elem()
	wrapperVal.Field(0).Set(proxiedVal)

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

// proxyNoTagType generates an exported shadow reflect.Type for an acyclic type with all
// "validate" tags stripped so leaf shadow types never trigger nested field validation.
func (this *proxyContext) proxyNoTagType(t reflect.Type) reflect.Type {
	if cached, ok := this.noTagCache[t]; ok {
		return cached
	}
	var out reflect.Type
	switch t.Kind() {
	case reflect.Pointer:
		out = reflect.PointerTo(this.proxyNoTagType(t.Elem()))
	case reflect.Slice:
		out = reflect.SliceOf(this.proxyNoTagType(t.Elem()))
	case reflect.Map:
		out = reflect.MapOf(this.proxyNoTagType(t.Key()), this.proxyNoTagType(t.Elem()))
	case reflect.Struct:
		fields := make([]reflect.StructField, 0, t.NumField())
		for f := range t.Fields() {
			sf := shadowStructField(&f, this.proxyNoTagType(f.Type))
			sf.Tag = stripValidateTag(sf.Tag)
			fields = append(fields, sf)
		}
		out = reflect.StructOf(fields)
	default:
		out = t
	}
	this.noTagCache[t] = out
	return out
}

// proxyStaticValue recursively builds a shadow value for an acyclic type using static proxyType.
func (this *proxyContext) proxyStaticValue(v reflect.Value) reflect.Value {
	return this.proxyStaticInto(v, proxyType(v.Type()))
}

// proxyStaticInto populates a shadow value of type targetType from an acyclic value v.
func (this *proxyContext) proxyStaticInto(v reflect.Value, targetType reflect.Type) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		elem := this.proxyStaticInto(v.Elem(), targetType.Elem())
		ptr := reflect.New(targetType.Elem())
		ptr.Elem().Set(elem)
		return ptr

	case reflect.Struct:
		if !v.CanAddr() {
			addrVal := reflect.New(v.Type())
			addrVal.Elem().Set(v)
			v = addrVal.Elem()
		}
		pval := reflect.New(targetType).Elem()
		for i := range v.Type().NumField() {
			f := v.Type().Field(i)
			fieldVal := v.Field(i)
			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}
			pval.Field(i).Set(this.proxyStaticInto(fieldVal, targetType.Field(i).Type))
		}
		return pval

	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		pval := reflect.MakeSlice(targetType, v.Len(), v.Cap())
		for i := range v.Len() {
			pval.Index(i).Set(this.proxyStaticInto(v.Index(i), targetType.Elem()))
		}
		return pval

	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		pval := reflect.MakeMap(targetType)
		iter := v.MapRange()
		for iter.Next() {
			pval.SetMapIndex(
				this.proxyStaticInto(iter.Key(), targetType.Key()),
				this.proxyStaticInto(iter.Value(), targetType.Elem()),
			)
		}
		return pval

	default:
		return v
	}
}

// shallowType returns the 1-level shadow reflect.Type for a cyclic struct type t:
// acyclic fields keep their full static shadow types and validate tags, while cyclic
// fields use O(1) tag-free leaf types so validator/v10 checks container, unique, required,
// omitempty, and cross-field eqfield/nefield tags without recursive type expansion.
func (this *proxyContext) shallowType(t reflect.Type) reflect.Type {
	if cached, ok := this.shallowCache[t]; ok {
		return cached
	}
	fields := make([]reflect.StructField, 0, t.NumField())
	for f := range t.Fields() {
		var ft reflect.Type
		if this.isCyclic(f.Type) {
			ft = this.leafType(f.Type)
		} else {
			ft = proxyType(f.Type)
		}
		fields = append(fields, shadowStructField(&f, ft))
	}
	out := reflect.StructOf(fields)
	this.shallowCache[t] = out
	return out
}

// leafType returns an O(1) tag-free shadow reflect.Type for a cyclic field type t,
// collapsing any nested cyclic fields inside a leaf struct to zero-depth placeholders.
func (this *proxyContext) leafType(t reflect.Type) reflect.Type {
	if cached, ok := this.leafCache[t]; ok {
		return cached
	}
	var out reflect.Type
	switch t.Kind() {
	case reflect.Pointer:
		out = reflect.PointerTo(this.leafElemType(t.Elem()))
	case reflect.Slice:
		out = reflect.SliceOf(this.leafElemType(t.Elem()))
	case reflect.Map:
		out = reflect.MapOf(this.leafElemType(t.Key()), this.leafElemType(t.Elem()))
	default:
		// isCyclic only returns true for Pointer, Slice, Map, and Struct.
		out = this.leafStructType(t)
	}
	this.leafCache[t] = out
	return out
}

// leafElemType returns the depth-0 leaf type for a struct element or terminal placeholder
// for nested cyclic containers so leaf types never recurse.
func (this *proxyContext) leafElemType(t reflect.Type) reflect.Type {
	if !this.isCyclic(t) {
		return this.proxyNoTagType(t)
	}
	if t.Kind() == reflect.Struct {
		return this.leafStructType(t)
	}
	return placeholderType
}

// leafTerminalType returns the fixed-depth placeholder type for cyclic fields nested
// inside a leaf struct, terminating all recursion in O(1) type size.
func (this *proxyContext) leafTerminalType(t reflect.Type) reflect.Type {
	if !this.isCyclic(t) {
		return this.proxyNoTagType(t)
	}
	switch t.Kind() {
	case reflect.Pointer:
		return reflect.PointerTo(placeholderType)
	case reflect.Slice:
		return reflect.SliceOf(placeholderType)
	case reflect.Map:
		return reflect.MapOf(this.leafTerminalType(t.Key()), placeholderType)
	default:
		return placeholderType
	}
}

// leafStructType builds the tag-free depth-0 shadow struct type for cyclic struct t.
func (this *proxyContext) leafStructType(t reflect.Type) reflect.Type {
	if cached, ok := this.leafCache[t]; ok {
		return cached
	}
	fields := make([]reflect.StructField, 0, t.NumField())
	for f := range t.Fields() {
		sf := shadowStructField(&f, this.leafTerminalType(f.Type))
		sf.Tag = stripValidateTag(sf.Tag)
		fields = append(fields, sf)
	}
	out := reflect.StructOf(fields)
	this.leafCache[t] = out
	return out
}

// fillLeaf populates a tag-free leaf shadow value of type targetType from v, preserving
// nilness, slice/map lengths, and all acyclic field values for unique/required/omitempty checks.
func (this *proxyContext) fillLeaf(v reflect.Value, targetType reflect.Type) reflect.Value {
	if !this.isCyclic(v.Type()) {
		return this.proxyStaticInto(v, targetType)
	}
	if targetType == placeholderType {
		return reflect.Zero(placeholderType)
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		elem := this.fillLeaf(v.Elem(), targetType.Elem())
		ptr := reflect.New(targetType.Elem())
		ptr.Elem().Set(elem)
		return ptr

	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		pval := reflect.MakeSlice(targetType, v.Len(), v.Cap())
		for i := range v.Len() {
			pval.Index(i).Set(this.fillLeaf(v.Index(i), targetType.Elem()))
		}
		return pval

	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		pval := reflect.MakeMap(targetType)
		iter := v.MapRange()
		for iter.Next() {
			pk := this.fillLeaf(iter.Key(), targetType.Key())
			pv := this.fillLeaf(iter.Value(), targetType.Elem())
			pval.SetMapIndex(pk, pv)
		}
		return pval

	default:
		// isCyclic only returns true for Pointer, Slice, Map, and Struct.
		if !v.CanAddr() {
			addrVal := reflect.New(v.Type())
			addrVal.Elem().Set(v)
			v = addrVal.Elem()
		}
		pval := reflect.New(targetType).Elem()
		for i := range v.Type().NumField() {
			f := v.Type().Field(i)
			fieldVal := v.Field(i)
			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}
			pval.Field(i).Set(this.fillLeaf(fieldVal, targetType.Field(i).Type))
		}
		return pval
	}
}

// walkOptions carries traversal flags for recursive cyclic node validation.
type walkOptions struct {
	skipValidate bool
	omitZero     bool
}

// walkCyclic traverses a cyclic value graph node-by-node with active-ancestor cycle detection
// and completed-node DAG memoization, validating each cyclic struct node with its O(1) shallow shadow.
func (this *proxyContext) walkCyclic(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if !this.isCyclic(v.Type()) {
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		return this.walkCyclicPointer(validatorSrc, v, namespace, opts)
	case reflect.Slice:
		return this.walkCyclicSlice(validatorSrc, v, namespace, opts)
	case reflect.Map:
		return this.walkCyclicMap(validatorSrc, v, namespace, opts)
	default:
		// isCyclic only returns true for Pointer, Slice, Map, and Struct.
		return this.walkCyclicStruct(validatorSrc, v, namespace, opts)
	}
}

// walkCyclicPointer tracks active pointer ancestors, skips nil or already-completed targets,
// and recurses into the pointed-to value.
func (this *proxyContext) walkCyclicPointer(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if v.IsNil() {
		return nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	if _, done := this.completed[key]; done {
		return nil
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	if err := this.walkCyclic(validatorSrc, v.Elem(), namespace, opts); err != nil {
		return err
	}
	this.completed[key] = struct{}{}
	return nil
}

// walkCyclicSlice tracks active slice views (including slice length so prefix views sharing
// a backing array are not mistaken for cycles), skips nil/empty/completed views, and recurses
// into each element while respecting dive,omitempty on zero-value elements.
func (this *proxyContext) walkCyclicSlice(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if v.IsNil() || v.Len() == 0 {
		return nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer(), length: v.Len()}
	if _, exists := this.active[key]; exists {
		return NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	if _, done := this.completed[key]; done {
		return nil
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	elemOpts := walkOptions{skipValidate: opts.skipValidate}
	for i := range v.Len() {
		elem := v.Index(i)
		if opts.omitZero && elem.IsZero() {
			continue
		}
		if err := this.walkCyclic(validatorSrc, elem, fmt.Sprintf("%s[%d]", namespace, i), elemOpts); err != nil {
			return err
		}
	}
	this.completed[key] = struct{}{}
	return nil
}

// walkCyclicMap tracks active map references, skips nil/empty/completed maps, and recurses
// into cyclic keys and values while respecting dive,omitempty on zero-value entries.
func (this *proxyContext) walkCyclicMap(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if v.IsNil() || v.Len() == 0 {
		return nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	if _, done := this.completed[key]; done {
		return nil
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	entryOpts := walkOptions{skipValidate: opts.skipValidate}
	iter := v.MapRange()
	for iter.Next() {
		mk := iter.Key()
		mv := iter.Value()
		entryNS := fmt.Sprintf("%s[%v]", namespace, mk)
		if err := this.walkCyclic(validatorSrc, mk, entryNS, entryOpts); err != nil {
			return err
		}
		if opts.omitZero && mv.IsZero() {
			continue
		}
		if err := this.walkCyclic(validatorSrc, mv, entryNS, entryOpts); err != nil {
			return err
		}
	}
	this.completed[key] = struct{}{}
	return nil
}

// walkCyclicStruct validates v using its O(1) shallow shadow type (unless skipped via validate:"-"),
// records any validation errors under namespace, and recurses into every cyclic field.
func (this *proxyContext) walkCyclicStruct(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if !v.CanAddr() {
		addrVal := reflect.New(v.Type())
		addrVal.Elem().Set(v)
		v = addrVal.Elem()
	}

	t := v.Type()
	if !opts.skipValidate {
		pt := this.shallowType(t)
		pval := reflect.New(pt).Elem()
		for i := range t.NumField() {
			f := t.Field(i)
			fieldVal := v.Field(i)
			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}
			ft := pt.Field(i).Type
			if this.isCyclic(f.Type) {
				pval.Field(i).Set(this.fillLeaf(fieldVal, ft))
			} else {
				pval.Field(i).Set(this.proxyStaticInto(fieldVal, ft))
			}
		}

		wrapperField := reflect.StructField{Name: "Root", Type: pt}
		wrapperType := reflect.StructOf([]reflect.StructField{wrapperField})
		wrapperVal := reflect.New(wrapperType).Elem()
		wrapperVal.Field(0).Set(pval)

		if err := validatorSrc.Validate(wrapperVal.Addr().Interface()); err != nil {
			valErrs, ok := errors.AsType[validator.ValidationErrors](err)
			if !ok {
				return NewErrorFrom(err)
			}
			for _, fe := range valErrs {
				_, rel, hasRel := strings.Cut(fe.Namespace(), ".")
				ns := namespace
				if hasRel {
					ns = namespace + "." + rel
				}
				this.issues = append(this.issues, fieldValidationIssue{fe: fe, namespace: ns})
			}
		}
	}

	for i := range t.NumField() {
		f := t.Field(i)
		if !this.isCyclic(f.Type) {
			continue
		}
		fieldVal := v.Field(i)
		if !f.IsExported() {
			fieldVal = UnprotectValue(fieldVal)
		}
		vTag := f.Tag.Get("validate")
		childOpts := walkOptions{
			skipValidate: opts.skipValidate || vTag == "-",
			omitZero:     hasDiveOmitEmpty(vTag),
		}
		childNS := namespace + "." + f.Name

		if err := this.walkCyclic(validatorSrc, fieldVal, childNS, childOpts); err != nil {
			return err
		}
	}
	return nil
}
