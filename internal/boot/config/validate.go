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

// leafPtrSentinel is a non-zero-sized sentinel struct used as the target of non-struct
// cyclic pointer map keys so nil keys stay nil and distinct non-nil keys never coalesce.
type leafPtrSentinel struct {
	Addr uintptr
}

var (
	leafPtrSentinelType    = reflect.TypeFor[leafPtrSentinel]()
	leafPtrSentinelPtrType = reflect.PointerTo(leafPtrSentinelType)
)

// leafKeySentinel is a comparable fixed-size map key preserving exact Go key equality
// for cyclic keys inside tag-free terminal maps.
type leafKeySentinel struct {
	ID uint64
}

var leafKeySentinelType = reflect.TypeFor[leafKeySentinel]()

// leafKeyLookup pairs a map key's runtime type and value so distinct comparable keys receive
// distinct sentinel IDs while equal keys receive the same ID.
type leafKeyLookup struct {
	typ reflect.Type
	val any
}

// validationMode distinguishes full validation from dive,omitempty and cycle-only traversal
// when recording completed DAG nodes.
type validationMode uint8

const (
	modeFull validationMode = iota
	modeOmitZero
	modeSkip
)

// visitKey uniquely identifies a reference value on the active DFS stack or completed set
// by type, starting address, and slice length so struct pointers sharing an address with
// their first field and shorter prefix slice views sharing a backing array never collide.
type visitKey struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}

// completedKey pairs a reference identity with the validation mode and per-level dive flags
// completed for it so a skipped, dive,omitempty/omitzero, dive,structonly, or shallower
// traversal never suppresses a later stronger validation pass.
type completedKey struct {
	diveFlags string
	ref       visitKey
	mode      validationMode
}

// rebasedFieldError wraps a validator.FieldError to expose its full tag-resolved and
// Go-struct namespaces after node-by-node validation of cyclic structs.
type rebasedFieldError struct {
	validator.FieldError
	namespace       string
	structNamespace string
}

// Namespace returns the full rebased tag-resolved namespace path.
func (e rebasedFieldError) Namespace() string {
	return e.namespace
}

// StructNamespace returns the full rebased Go struct field namespace path.
func (e rebasedFieldError) StructNamespace() string {
	return e.structNamespace
}

// Per-level dive directive flag bits encoded onto ASCII '0' bytes inside validateTagInfo.diveFlags.
const (
	diveFlagOmit uint8 = 1 << iota
	diveFlagSkip
)

// diveLevelMode converts one encoded per-level dive flag byte into its validationMode,
// giving structonly/nostructlevel skip precedence over omitempty/omitzero.
func diveLevelMode(flag byte) validationMode {
	if flag&diveFlagSkip != 0 {
		return modeSkip
	}
	if flag&diveFlagOmit != 0 {
		return modeOmitZero
	}
	return modeFull
}

// validateTagInfo summarizes validator descent directives extracted from a field's validate tag.
type validateTagInfo struct {
	diveFlags     string
	skip          bool
	structOnly    bool
	noStructLevel bool
	omitEmpty     bool
	omitZero      bool
	dive          bool
}

// parseValidateTag extracts descent-controlling directives from a validator/v10 tag string,
// matching dive only as a complete comma-separated directive, ignoring map-key directives
// (between keys and endkeys), and recording omitempty/omitzero/structonly/nostructlevel per
// outer dive level.
func parseValidateTag(tag string) validateTagInfo {
	if tag == "-" {
		return validateTagInfo{skip: true}
	}
	var info validateTagInfo
	inKeys := false
	var flags []byte
	for part := range strings.SplitSeq(tag, ",") {
		if !info.dive {
			switch part {
			case "dive":
				info.dive = true
				flags = append(flags, '0')
			case "structonly":
				info.structOnly = true
			case "nostructlevel":
				info.noStructLevel = true
			case "omitempty":
				info.omitEmpty = true
			case "omitzero":
				info.omitZero = true
			}
			continue
		}
		switch part {
		case "keys":
			inKeys = true
		case "endkeys":
			inKeys = false
		case "dive":
			if !inKeys {
				flags = append(flags, '0')
			}
		case "omitempty", "omitzero":
			if !inKeys {
				flags[len(flags)-1] |= diveFlagOmit
			}
		case "structonly", "nostructlevel":
			if !inKeys {
				flags[len(flags)-1] |= diveFlagSkip
			}
		}
	}
	info.diveFlags = string(flags)
	return info
}

// walkOptions carries traversal context, validation mode, and per-level dive flags for
// recursive cyclic validation.
type walkOptions struct {
	structNamespace string
	diveFlags       string
	mode            validationMode
}

// leafTagMode selects whether acyclic elements or map keys inside a cyclic container retain
// their validate tags during leaf shadow projection.
type leafTagMode uint8

const (
	stripLeafTags leafTagMode = iota
	preserveLeafTags
)

// leafOptions controls how leaf shadow projection preserves validation tags on acyclic
// collection elements and guards against same-depth self-referential pointer type cycles.
type leafOptions struct {
	seenPtrs map[reflect.Type]struct{}
	valTags  leafTagMode
}

// shadowPtrKey identifies a projected shadow pointer allocation by original pointer identity
// and target shadow pointer type so shared pointers remain equal and distinct pointers stay distinct.
type shadowPtrKey struct {
	target reflect.Type
	ref    visitKey
}

// proxyContext caches type-cycle checks, builds O(1) shallow and leaf shadow types per original
// Go type, tracks active ancestor references for cycle detection, memoizes completed DAG nodes
// per validation mode, and preserves shadow pointer identity across map keys and comparisons.
type proxyContext struct {
	cyclicCache     map[reflect.Type]bool
	shallowCache    map[reflect.Type]reflect.Type
	leafCache       map[reflect.Type]reflect.Type
	leafDepth1Cache map[reflect.Type]reflect.Type
	noTagCache      map[reflect.Type]reflect.Type
	shadowPtrs      map[shadowPtrKey]reflect.Value
	keyIDs          map[leafKeyLookup]uint64
	active          map[visitKey]struct{}
	completed       map[completedKey]struct{}
	valErrs         validator.ValidationErrors
	nextKeyID       uint64
}

// newProxyContext constructs a fresh proxyContext for a single validation invocation.
func newProxyContext() *proxyContext {
	return &proxyContext{
		cyclicCache:     map[reflect.Type]bool{},
		shallowCache:    map[reflect.Type]reflect.Type{},
		leafCache:       map[reflect.Type]reflect.Type{},
		leafDepth1Cache: map[reflect.Type]reflect.Type{},
		noTagCache:      map[reflect.Type]reflect.Type{},
		shadowPtrs:      map[shadowPtrKey]reflect.Value{},
		keyIDs:          map[leafKeyLookup]uint64{},
		active:          map[visitKey]struct{}{},
		completed:       map[completedKey]struct{}{},
	}
}

// isCompleted reports whether key has already been traversed under opts or a strictly stronger mode.
func (this *proxyContext) isCompleted(key visitKey, opts walkOptions) bool {
	if _, ok := this.completed[completedKey{ref: key, diveFlags: opts.diveFlags, mode: modeFull}]; ok {
		return true
	}
	if opts.mode >= modeOmitZero {
		if _, ok := this.completed[completedKey{ref: key, diveFlags: opts.diveFlags, mode: modeOmitZero}]; ok {
			return true
		}
	}
	if opts.mode == modeSkip {
		_, ok := this.completed[completedKey{ref: key, diveFlags: opts.diveFlags, mode: modeSkip}]
		return ok
	}
	return false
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

// resolveConfigFieldName resolves the configuration diagnostic name for field using the same
// tag precedence as validator registration.
func resolveConfigFieldName(field *reflect.StructField) string {
	if cfg, ok := field.Tag.Lookup("config"); ok && cfg != "" {
		return cfg
	}
	if private, ok := field.Tag.Lookup("private"); ok && private != "" {
		return private
	}
	if tag := GetFieldFirstTag(field, []string{"json", "form", "xml", "field"}); tag != "" {
		return tag
	}
	return utils.LowerCamelCase(field.Name)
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
		return resolveConfigFieldName(&field)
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

	opts := walkOptions{structNamespace: rootName, mode: modeFull}
	if err := ctx.walkCyclic(v, val, rootName, opts); err != nil {
		return err
	}
	if len(ctx.valErrs) > 0 {
		return NewValidationError(ctx.valErrs, translateValidationErrors(v, ctx.valErrs))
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
// fields use O(1) tag-free leaf types (retaining every container level requested by dive)
// so validator/v10 checks container, unique, required, omitempty, and cross-field
// eqfield/nefield tags without recursive type expansion.
func (this *proxyContext) shallowType(t reflect.Type) reflect.Type {
	if cached, ok := this.shallowCache[t]; ok {
		return cached
	}
	fields := make([]reflect.StructField, 0, t.NumField())
	for f := range t.Fields() {
		var ft reflect.Type
		if this.isCyclic(f.Type) {
			info := parseValidateTag(f.Tag.Get("validate"))
			opts := leafOptions{valTags: stripLeafTags}
			if info.dive {
				opts.valTags = preserveLeafTags
			}
			ft = this.leafTypeWithDepth(f.Type, len(info.diveFlags), opts)
		} else {
			ft = proxyType(f.Type)
		}
		fields = append(fields, shadowStructField(&f, ft))
	}
	out := reflect.StructOf(fields)
	this.shallowCache[t] = out
	return out
}

// acyclicLeafType projects an acyclic type t with or without validate tags according to mode.
func (this *proxyContext) acyclicLeafType(t reflect.Type, mode leafTagMode) reflect.Type {
	if mode == preserveLeafTags {
		return proxyType(t)
	}
	return this.proxyNoTagType(t)
}

// leafTypeWithDepth preserves depth nested container layers requested by repeated dive
// directives (guarding repeated pointer types within each dive depth and resetting that guard
// whenever a slice or map consumes a depth level) before terminating at the bounded leaf type.
func (this *proxyContext) leafTypeWithDepth(t reflect.Type, depth int, opts leafOptions) reflect.Type {
	if !this.isCyclic(t) {
		return this.acyclicLeafType(t, opts.valTags)
	}
	if depth <= 1 {
		return this.leafType(t, opts)
	}
	switch t.Kind() {
	case reflect.Pointer:
		if opts.seenPtrs == nil {
			opts.seenPtrs = map[reflect.Type]struct{}{}
		} else if _, ok := opts.seenPtrs[t]; ok {
			return this.leafType(t, opts)
		}
		opts.seenPtrs[t] = struct{}{}
		return reflect.PointerTo(this.leafTypeWithDepth(t.Elem(), depth, opts))
	case reflect.Slice:
		opts.seenPtrs = nil
		return reflect.SliceOf(this.leafTypeWithDepth(t.Elem(), depth-1, opts))
	case reflect.Map:
		keyType := this.leafMapKeyType(t.Key())
		opts.seenPtrs = nil
		return reflect.MapOf(keyType, this.leafTypeWithDepth(t.Elem(), depth-1, opts))
	default:
		return this.leafType(t, opts)
	}
}

// leafType returns an O(1) shadow reflect.Type for a cyclic field type t, collapsing nested
// cyclic references inside a leaf struct to kind-preserving terminal types while preserving
// validation tags on acyclic collection elements according to opts.
func (this *proxyContext) leafType(t reflect.Type, opts leafOptions) reflect.Type {
	switch t.Kind() {
	case reflect.Pointer:
		return reflect.PointerTo(this.leafElemType(t.Elem(), opts.valTags))
	case reflect.Slice:
		return reflect.SliceOf(this.leafElemType(t.Elem(), opts.valTags))
	case reflect.Map:
		return reflect.MapOf(this.leafMapKeyType(t.Key()), this.leafElemType(t.Elem(), opts.valTags))
	default:
		// isCyclic only returns true for Pointer, Slice, Map, and Struct.
		return this.leafStructType(t)
	}
}

// leafMapKeyType resolves the leaf key type for a cyclic map. Struct and pointer-to-struct
// keys reuse leafStructType so zero-value required checks and cross-field tags such as eqfield
// match sibling fields, while non-struct cyclic pointers use leafPtrSentinelPtrType so nil
// keys stay nil and distinct non-nil keys never coalesce.
func (this *proxyContext) leafMapKeyType(t reflect.Type) reflect.Type {
	if !this.isCyclic(t) {
		return this.proxyNoTagType(t)
	}
	if t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
		return reflect.PointerTo(this.leafStructType(t.Elem()))
	}
	if t.Kind() == reflect.Pointer {
		return leafPtrSentinelPtrType
	}
	return this.leafStructType(t)
}

// leafElemType returns the depth-0 leaf type for a struct or pointer-to-struct element
// (preserving exported fields for rules such as unique=Field), or the kind-preserving
// terminal shape for nested cyclic containers, preserving tags on acyclic elements according
// to mode.
func (this *proxyContext) leafElemType(t reflect.Type, mode leafTagMode) reflect.Type {
	if !this.isCyclic(t) {
		return this.acyclicLeafType(t, mode)
	}
	if t.Kind() == reflect.Struct {
		return this.leafStructType(t)
	}
	if t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
		return reflect.PointerTo(this.leafStructType(t.Elem()))
	}
	return this.leafTerminalType(t, nil, 1)
}

// leafTerminalType returns the bounded terminal shadow type for cyclic fields nested inside
// a leaf struct. When structDepth > 0, pointer-to-struct targets expand one extra tag-free
// struct level (leafDepth1Struct) so unique=Field compares pointee values rather than
// addresses; nested maps use leafKeySentinelType for cyclic keys so distinct keys survive;
// and fixed pointer chains are preserved while guarding repeated pointer types.
func (this *proxyContext) leafTerminalType(t reflect.Type, seenPtrs map[reflect.Type]struct{}, structDepth int) reflect.Type {
	if !this.isCyclic(t) {
		return this.proxyNoTagType(t)
	}
	switch t.Kind() {
	case reflect.Pointer:
		if seenPtrs == nil {
			seenPtrs = map[reflect.Type]struct{}{}
		} else if _, ok := seenPtrs[t]; ok {
			return reflect.PointerTo(placeholderType)
		}
		if t.Elem().Kind() == reflect.Struct {
			if structDepth > 0 {
				return reflect.PointerTo(this.leafDepth1Struct(t.Elem()))
			}
			return reflect.PointerTo(placeholderType)
		}
		seenPtrs[t] = struct{}{}
		return reflect.PointerTo(this.leafTerminalType(t.Elem(), seenPtrs, structDepth))
	case reflect.Slice:
		return reflect.SliceOf(placeholderType)
	case reflect.Map:
		keyType := leafKeySentinelType
		if !this.isCyclic(t.Key()) {
			keyType = this.proxyNoTagType(t.Key())
		}
		return reflect.MapOf(keyType, placeholderType)
	default:
		// Inline structs cannot form a value-only cycle in Go, so recursing through struct
		// fields always terminates at a pointer, slice, or map boundary.
		fields := make([]reflect.StructField, 0, t.NumField())
		for f := range t.Fields() {
			sf := shadowStructField(&f, this.leafTerminalType(f.Type, seenPtrs, structDepth))
			sf.Tag = stripValidateTag(sf.Tag)
			fields = append(fields, sf)
		}
		return reflect.StructOf(fields)
	}
}

// leafDepth1Struct builds the bounded tag-free depth-1 shadow struct type for pointees of
// cyclic struct pointers inside a leaf struct so unique=Field compares pointee values in O(1) type size.
func (this *proxyContext) leafDepth1Struct(t reflect.Type) reflect.Type {
	if cached, ok := this.leafDepth1Cache[t]; ok {
		return cached
	}
	fields := make([]reflect.StructField, 0, t.NumField())
	for f := range t.Fields() {
		sf := shadowStructField(&f, this.leafTerminalType(f.Type, nil, 0))
		sf.Tag = stripValidateTag(sf.Tag)
		fields = append(fields, sf)
	}
	out := reflect.StructOf(fields)
	this.leafDepth1Cache[t] = out
	return out
}

// leafStructType builds the tag-free depth-0 shadow struct type for cyclic struct t.
func (this *proxyContext) leafStructType(t reflect.Type) reflect.Type {
	if cached, ok := this.leafCache[t]; ok {
		return cached
	}
	fields := make([]reflect.StructField, 0, t.NumField())
	for f := range t.Fields() {
		sf := shadowStructField(&f, this.leafTerminalType(f.Type, nil, 1))
		sf.Tag = stripValidateTag(sf.Tag)
		fields = append(fields, sf)
	}
	out := reflect.StructOf(fields)
	this.leafCache[t] = out
	return out
}

// fillLeaf populates a tag-free leaf shadow value of type targetType from v, preserving
// nilness, slice/map lengths, map-key pointer identity, inline cyclic struct zero-ness,
// and all acyclic field values for unique/required/omitempty checks.
func (this *proxyContext) fillLeaf(v reflect.Value, targetType reflect.Type) reflect.Value {
	if targetType == placeholderType {
		return reflect.Zero(placeholderType)
	}
	if targetType == leafKeySentinelType {
		lk := leafKeyLookup{typ: v.Type(), val: v.Interface()}
		id, ok := this.keyIDs[lk]
		if !ok {
			this.nextKeyID++
			id = this.nextKeyID
			this.keyIDs[lk] = id
		}
		return reflect.ValueOf(leafKeySentinel{ID: id})
	}
	if !this.isCyclic(v.Type()) {
		return this.proxyStaticInto(v, targetType)
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(targetType)
		}
		pk := shadowPtrKey{target: targetType, ref: visitKey{typ: v.Type(), ptr: v.Pointer()}}
		if existing, ok := this.shadowPtrs[pk]; ok {
			return existing
		}
		var ptr reflect.Value
		if targetType == leafPtrSentinelPtrType {
			ptr = reflect.New(leafPtrSentinelType)
			ptr.Elem().Field(0).SetUint(uint64(v.Pointer()))
		} else {
			elem := this.fillLeaf(v.Elem(), targetType.Elem())
			ptr = reflect.New(targetType.Elem())
			ptr.Elem().Set(elem)
		}
		this.shadowPtrs[pk] = ptr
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

// walkCyclic traverses a cyclic value graph node-by-node with active-ancestor cycle detection
// and mode-aware completed-node DAG memoization, validating each cyclic struct node with its
// O(1) shallow shadow type.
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

// isContainerType reports whether t is a slice or map, directly or through pointer wrappers,
// guarding against self-referential pointer types.
func isContainerType(t reflect.Type) bool {
	var seen map[reflect.Type]struct{}
	for t.Kind() == reflect.Pointer {
		if seen == nil {
			seen = map[reflect.Type]struct{}{}
		} else if _, ok := seen[t]; ok {
			return false
		}
		seen[t] = struct{}{}
		t = t.Elem()
	}
	return t.Kind() == reflect.Slice || t.Kind() == reflect.Map
}

// containerElemMode computes the validation mode and remaining per-level dive flags for an
// element inside a slice or map so nested containers (including pointer-wrapped ones) stop
// being validated once outer dive directives are exhausted and retain each level's own
// omitempty/omitzero/structonly/nostructlevel rule while cycle detection continues.
func containerElemMode(parentMode validationMode, diveFlags string, elem reflect.Value) (mode validationMode, nextFlags string) {
	if parentMode == modeSkip {
		return modeSkip, ""
	}
	if len(diveFlags) > 1 {
		nextFlags = diveFlags[1:]
	}
	if isContainerType(elem.Type()) {
		if nextFlags == "" {
			return modeSkip, ""
		}
		return diveLevelMode(nextFlags[0]), nextFlags
	}
	return modeFull, nextFlags
}

// walkCyclicPointer tracks active pointer ancestors, skips nil or already-completed targets
// for the current validation mode, and recurses into the pointed-to value.
func (this *proxyContext) walkCyclicPointer(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if v.IsNil() {
		return nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	if this.isCompleted(key, opts) {
		return nil
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	if err := this.walkCyclic(validatorSrc, v.Elem(), namespace, opts); err != nil {
		return err
	}
	this.completed[completedKey{ref: key, diveFlags: opts.diveFlags, mode: opts.mode}] = struct{}{}
	return nil
}

// walkCyclicSlice tracks active slice views (including slice length so prefix views sharing
// a backing array are not mistaken for cycles), skips nil/empty/completed views for the current
// validation mode, and recurses into each element while respecting per-level dive directives.
func (this *proxyContext) walkCyclicSlice(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if v.IsNil() || v.Len() == 0 {
		return nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer(), length: v.Len()}
	if _, exists := this.active[key]; exists {
		return NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	if this.isCompleted(key, opts) {
		return nil
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	for i := range v.Len() {
		elem := v.Index(i)
		if opts.mode == modeOmitZero && elem.IsZero() {
			continue
		}
		elemMode, nextFlags := containerElemMode(opts.mode, opts.diveFlags, elem)
		elemOpts := walkOptions{
			structNamespace: fmt.Sprintf("%s[%d]", opts.structNamespace, i),
			diveFlags:       nextFlags,
			mode:            elemMode,
		}
		if err := this.walkCyclic(validatorSrc, elem, fmt.Sprintf("%s[%d]", namespace, i), elemOpts); err != nil {
			return err
		}
	}
	this.completed[completedKey{ref: key, diveFlags: opts.diveFlags, mode: opts.mode}] = struct{}{}
	return nil
}

// walkCyclicMap tracks active map references, skips nil/empty/completed maps for the current
// validation mode, checks map keys for cycles without validating key struct fields (matching
// validator/v10's endkeys boundary), and recurses into cyclic values while respecting per-level
// dive directives.
func (this *proxyContext) walkCyclicMap(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if v.IsNil() || v.Len() == 0 {
		return nil
	}
	key := visitKey{typ: v.Type(), ptr: v.Pointer()}
	if _, exists := this.active[key]; exists {
		return NewError(configErrorName, fmt.Sprintf("cyclic reference detected while validating type %s", v.Type()))
	}
	if this.isCompleted(key, opts) {
		return nil
	}
	this.active[key] = struct{}{}
	defer delete(this.active, key)

	iter := v.MapRange()
	for iter.Next() {
		mk := iter.Key()
		mv := iter.Value()
		entryNS := fmt.Sprintf("%s[%v]", namespace, mk)
		entrySNS := fmt.Sprintf("%s[%v]", opts.structNamespace, mk)
		if err := this.walkCyclic(validatorSrc, mk, entryNS, walkOptions{structNamespace: entrySNS, mode: modeSkip}); err != nil {
			return err
		}
		if opts.mode == modeOmitZero && mv.IsZero() {
			continue
		}
		valMode, valFlags := containerElemMode(opts.mode, opts.diveFlags, mv)
		if err := this.walkCyclic(validatorSrc, mv, entryNS, walkOptions{structNamespace: entrySNS, diveFlags: valFlags, mode: valMode}); err != nil {
			return err
		}
	}
	this.completed[completedKey{ref: key, diveFlags: opts.diveFlags, mode: opts.mode}] = struct{}{}
	return nil
}

// childValidationMode determines the validation descent mode for a cyclic struct field f
// while keeping cycle detection active even when validation is skipped.
func childValidationMode(parentMode validationMode, f *reflect.StructField, fieldVal reflect.Value) validationMode {
	if parentMode == modeSkip {
		return modeSkip
	}
	info := parseValidateTag(f.Tag.Get("validate"))
	switch {
	case info.skip || info.structOnly || info.noStructLevel:
		return modeSkip
	case isContainerType(fieldVal.Type()) && !info.dive:
		return modeSkip
	case (info.omitEmpty || info.omitZero) && fieldVal.Kind() == reflect.Struct && fieldVal.IsZero():
		return modeSkip
	case info.diveFlags != "":
		return diveLevelMode(info.diveFlags[0])
	default:
		return modeFull
	}
}

// walkCyclicStruct validates v using its O(1) shallow shadow type (when opts.mode != modeSkip),
// rebases collected FieldErrors onto full tag-resolved and struct namespaces, and recurses into
// every cyclic field according to validator descent directives.
func (this *proxyContext) walkCyclicStruct(validatorSrc i18n.MessageSourceValidator, v reflect.Value, namespace string, opts walkOptions) Error {
	if !v.CanAddr() {
		addrVal := reflect.New(v.Type())
		addrVal.Elem().Set(v)
		v = addrVal.Elem()
	}

	t := v.Type()
	if opts.mode != modeSkip {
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
				_, sRel, hasSRel := strings.Cut(fe.StructNamespace(), ".")
				sns := opts.structNamespace
				if hasSRel {
					sns = opts.structNamespace + "." + sRel
				}
				this.valErrs = append(this.valErrs, rebasedFieldError{
					FieldError:      fe,
					namespace:       ns,
					structNamespace: sns,
				})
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
		info := parseValidateTag(f.Tag.Get("validate"))
		childOpts := walkOptions{
			structNamespace: opts.structNamespace + "." + strings.ToUpper(f.Name[:1]) + f.Name[1:],
			diveFlags:       info.diveFlags,
			mode:            childValidationMode(opts.mode, &f, fieldVal),
		}
		childNS := namespace + "." + resolveConfigFieldName(&f)
		if err := this.walkCyclic(validatorSrc, fieldVal, childNS, childOpts); err != nil {
			return err
		}
	}
	return nil
}
