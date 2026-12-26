package core

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// TagValueResolver transforms a raw annotation struct-tag string before type conversion.
// It provides an extension point for placeholder interpolation (e.g., configuration properties
// or localized messages).
type TagValueResolver func(raw string) (string, Error)

// TypeCacheOption configures a [TypeCache] instance.
type TypeCacheOption func(*TypeCache)

// WithTagValueResolver attaches a [TagValueResolver] to a [TypeCache].
func WithTagValueResolver(resolver TagValueResolver) TypeCacheOption {
	return func(tc *TypeCache) {
		tc.resolver = resolver
	}
}

// AnnotationPropertySpec describes a single struct-tag property derived from an annotation
// interface method (e.g., `_Name_Profile_Profiles() string`).
type AnnotationPropertySpec struct {
	// Type is the target Go type declared as the method's return value.
	Type reflect.Type
	// Name is the canonical property name (first segment after the leading underscore).
	Name string
	// Aliases lists additional accepted struct-tag names (including "_" for single-property annotations).
	Aliases []string
}

// AnnotationSchema holds the analyzed property definitions and alias index for an annotation interface.
type AnnotationSchema struct {
	Type       reflect.Type
	Properties map[string]AnnotationPropertySpec
	AliasIndex map[string]string
}

// AnnotationGroupModes defines the logical combination modes for [AnnotationGroup] fields.
type AnnotationGroupModes struct {
	ALL,
	ANY Enum[AnnotationGroupModes]
}

// AnnotationGroupMode is a type alias for Enum[AnnotationGroupModes].
type AnnotationGroupMode = Enum[AnnotationGroupModes]

// ParsedAnnotationGroup describes a discovered [AnnotationGroup] field on a struct
// (such as [ConditionalOnAll] or [ConditionalOnAny]), including its direct member fields
// and any nested annotation groups.
type ParsedAnnotationGroup struct {
	GroupType reflect.Type
	Fields    []reflect.StructField
	Groups    []ParsedAnnotationGroup
	Field     reflect.StructField
	Mode      AnnotationGroupMode
}

// AnnotationValues holds parsed and type-converted annotation struct-tag values,
// keyed strictly by each property's canonical name.
type AnnotationValues struct {
	schema  *AnnotationSchema
	values  map[string]any
	raw     map[string]string
	present bool
}

// Present reports whether the target struct embedded the requested annotation.
func (this *AnnotationValues) Present() bool {
	if this == nil {
		return false
	}
	return this.present
}

// Schema returns the [AnnotationSchema] used to parse these values.
func (this *AnnotationValues) Schema() *AnnotationSchema {
	if this == nil {
		return nil
	}
	return this.schema
}

// Has reports whether a value was explicitly provided for canonical property name.
func (this *AnnotationValues) Has(name string) bool {
	if this == nil {
		return false
	}
	_, ok := this.values[name]
	return ok
}

// Raw returns the resolved raw string value for canonical property name.
func (this *AnnotationValues) Raw(name string) (string, bool) {
	if this == nil {
		return "", false
	}
	v, ok := this.raw[name]
	return v, ok
}

// All returns a shallow copy of all parsed values keyed by canonical property name.
func (this *AnnotationValues) All() map[string]any {
	if this == nil || len(this.values) == 0 {
		return map[string]any{}
	}
	return maps.Clone(this.values)
}

// Get retrieves the typed value for canonical property name.
func (this *AnnotationValues) Get[T any](name string) (T, bool) {
	var zero T
	if this == nil {
		return zero, false
	}
	val, ok := this.values[name]
	if !ok {
		return zero, false
	}
	typed, ok := val.(T)
	if !ok {
		return zero, false
	}
	return typed, true
}

// GetOrDefault retrieves the typed value for canonical property name, or returns fallback if absent.
func (this *AnnotationValues) GetOrDefault[T any](name string, fallback T) T {
	if val, ok := this.Get[T](name); ok {
		return val
	}
	return fallback
}

// GetOptional retrieves the typed value for canonical property name wrapped in an [Optional].
func (this *AnnotationValues) GetOptional[T any](name string) Optional[T] {
	if val, ok := this.Get[T](name); ok {
		return OptionalOf(val)
	}
	return OptionalEmpty[T]()
}

// TypeCache provides cached runtime type discovery, struct annotation field lookup,
// and centralized annotation schema analysis and struct-tag parsing.
type TypeCache struct {
	resolver       TagValueResolver
	config         TagConfigProvider
	validator      TagStructValidator
	schemas        sync.Map // map[reflect.Type]*AnnotationSchema
	bindingSchemas sync.Map // map[reflect.Type]*bindingStructSchema
}

// DefaultTypeCache is the default package-level [TypeCache] backed by the active
// runtime configuration and validation services.
var DefaultTypeCache = NewTypeCache()

// NewTypeCache creates a new [TypeCache] configured with opts.
func NewTypeCache(opts ...TypeCacheOption) *TypeCache {
	tc := &TypeCache{}
	for _, opt := range opts {
		if opt != nil {
			opt(tc)
		}
	}
	return tc
}

// WithResolver returns a shallow [TypeCache] using resolver while starting with its own schema cache.
func (this *TypeCache) WithResolver(resolver TagValueResolver) *TypeCache {
	return NewTypeCache(
		WithTagValueResolver(resolver),
		WithTagConfigProvider(this.config),
		WithTagStructValidator(this.validator),
	)
}

type emptyInterface struct {
	tab  unsafe.Pointer
	data unsafe.Pointer
}

var (
	discoveredTypesOnce sync.Once
	discoveredTypes     map[string]reflect.Type
)

// typelinks returns a slice of the sections in each module, and a slice of *rtype offsets in each module.
//
//go:linkname typelinks reflect.typelinks
func typelinks() (sections []unsafe.Pointer, offset [][]int32)

// resolveTypeOff resolves an *rtype offset from a base type.
//
//go:linkname resolveTypeOff reflect.resolveTypeOff
func resolveTypeOff(rtype unsafe.Pointer, off int32) unsafe.Pointer

func loadDiscoveredTypes() {
	discoveredTypes = make(map[string]reflect.Type)
	var obj any = reflect.TypeFor[int]()
	sections, offset := typelinks()
	for i, offs := range offset {
		rodata := sections[i]
		for _, off := range offs {
			//nolint:gosec // Required for runtime type discovery
			(*emptyInterface)(unsafe.Pointer(&obj)).data = resolveTypeOff(rodata, off)
			typ := obj.(reflect.Type)
			if typ.Kind() == reflect.Pointer {
				if _, ok := discoveredTypes[typ.String()]; !ok {
					discoveredTypes[typ.String()] = typ
				}
				if _, ok := discoveredTypes[typ.Elem().String()]; !ok {
					discoveredTypes[typ.Elem().String()] = typ.Elem()
				}
			}
		}
	}
}

func derefStructType(reflectType reflect.Type) (reflect.Type, bool) {
	if reflectType == nil {
		return nil, false
	}
	if reflectType.Kind() == reflect.Pointer {
		reflectType = reflectType.Elem()
	}
	if reflectType.Kind() != reflect.Struct {
		return nil, false
	}
	return reflectType, true
}

// FindTypesImplementingInterface returns a slice of reflect.Type (pointers to exported structs)
// implementing iface and all additional ifaces.
func (this *TypeCache) FindTypesImplementingInterface(iface reflect.Type, ifaces ...reflect.Type) []reflect.Type {
	discoveredTypesOnce.Do(loadDiscoveredTypes)
	implementingTypes := []reflect.Type{}

	for _, itype := range discoveredTypes {
		if itype.Kind() == reflect.Pointer && itype.Elem().Kind() == reflect.Struct {
			name := itype.Elem().Name()
			if name == "" {
				continue
			}
			if r, s := utf8.DecodeRuneInString(name); s == 0 || !unicode.IsUpper(r) {
				continue
			}
			if implements := itype.Implements(iface); implements {
				for _, other := range ifaces {
					if !itype.Implements(other) {
						implements = false
						break
					}
				}
				if implements {
					implementingTypes = append(implementingTypes, itype)
				}
			}
		}
	}
	return implementingTypes
}

// FindTypesImplementing returns all exported struct-pointer types implementing I
// (and any additional extra interfaces).
func (this *TypeCache) FindTypesImplementing[I any](extra ...reflect.Type) []reflect.Type {
	return this.FindTypesImplementingInterface(reflect.TypeFor[I](), extra...)
}

// InstantiateUniqueImplementer finds the unique exported struct-pointer type implementing I
// (and any extra interfaces) and instantiates it. Returns the zero value and false if 0 or >1 match.
func (this *TypeCache) InstantiateUniqueImplementer[I any](extra ...reflect.Type) (I, bool) {
	var zero I
	types := this.FindTypesImplementing[I](extra...)
	if len(types) != 1 {
		return zero, false
	}
	return reflect.New(types[0].Elem()).Interface().(I), true
}

type scopedAnnotationMarker struct{}

type scopedAnnotationKey struct {
	fieldType reflect.Type
	tag       reflect.StructTag
}

var (
	scopedAnnotationMarkerType = reflect.TypeFor[scopedAnnotationMarker]()
	scopedAnnotationTypeCache  sync.Map // map[scopedAnnotationKey]reflect.Type
)

func isValidExportedIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if i == 0 {
			if !unicode.IsUpper(r) {
				return false
			}
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

// ScopedAnnotationType returns a cached synthetic struct-pointer [reflect.Type] carrying
// a single annotation field so legacy evaluators calling [TypeCache.Parse] or
// [TypeCache.FindFieldWithAnnotation] on [Beam.AnnotatedType] can inspect grouped or
// repeated condition fields without triggering reflect.StructOf embedded-interface limits.
func (this *TypeCache) ScopedAnnotationType(field *reflect.StructField) reflect.Type {
	if field == nil || field.Type == nil {
		return nil
	}
	key := scopedAnnotationKey{fieldType: field.Type, tag: field.Tag}
	if cached, ok := scopedAnnotationTypeCache.Load(key); ok {
		return cached.(reflect.Type)
	}
	const markerFieldName = "RaysScopedMarker"
	fieldName := "Annotation"
	if name := field.Type.Name(); name != markerFieldName && isValidExportedIdentifier(name) {
		fieldName = name
	}
	st := reflect.StructOf([]reflect.StructField{
		{
			Name: markerFieldName,
			Type: scopedAnnotationMarkerType,
		},
		{
			Name: fieldName,
			Type: field.Type,
			Tag:  field.Tag,
		},
	})
	ptrType := reflect.PointerTo(st)
	actual, _ := scopedAnnotationTypeCache.LoadOrStore(key, ptrType)
	return actual.(reflect.Type)
}

func scopedAnnotationField(structType reflect.Type) (*reflect.StructField, bool) {
	if structType.NumField() == 2 && structType.Field(0).Type == scopedAnnotationMarkerType {
		f := structType.Field(1)
		f.Anonymous = true
		return &f, true
	}
	return nil, false
}

// FindFieldWithAnnotation returns the first anonymous interface field on reflectType whose exact type is A.
func (this *TypeCache) FindFieldWithAnnotation[A any](reflectType reflect.Type) *reflect.StructField {
	structType, ok := derefStructType(reflectType)
	if !ok {
		return nil
	}
	annotation := reflect.TypeFor[A]()
	if f, isScoped := scopedAnnotationField(structType); isScoped {
		if f.Type == annotation {
			return f
		}
		return nil
	}
	for field := range structType.Fields() {
		if !field.Anonymous || field.Type.Kind() != reflect.Interface {
			continue
		}
		if field.Type == annotation {
			return &field
		}
	}
	return nil
}

// HasAnnotation reports whether reflectType embeds annotation interface A directly.
func (this *TypeCache) HasAnnotation[A any](reflectType reflect.Type) bool {
	return this.FindFieldWithAnnotation[A](reflectType) != nil
}

// FindFieldForInterface returns the first anonymous interface field on reflectType implementing I.
func (this *TypeCache) FindFieldForInterface[I any](reflectType reflect.Type) *reflect.StructField {
	structType, ok := derefStructType(reflectType)
	if !ok {
		return nil
	}
	iface := reflect.TypeFor[I]()
	if f, isScoped := scopedAnnotationField(structType); isScoped {
		if f.Type.Kind() == reflect.Interface && f.Type.Implements(iface) {
			return f
		}
		return nil
	}
	for field := range structType.Fields() {
		if !field.Anonymous || field.Type.Kind() != reflect.Interface {
			continue
		}
		if field.Type.Implements(iface) {
			return &field
		}
	}
	return nil
}

// FindFieldsForInterface returns all anonymous interface fields on reflectType implementing I.
func (this *TypeCache) FindFieldsForInterface[I any](reflectType reflect.Type) []reflect.StructField {
	structType, ok := derefStructType(reflectType)
	if !ok {
		return nil
	}
	iface := reflect.TypeFor[I]()
	if f, isScoped := scopedAnnotationField(structType); isScoped {
		if f.Type.Kind() == reflect.Interface && f.Type.Implements(iface) {
			return []reflect.StructField{*f}
		}
		return nil
	}
	var fields []reflect.StructField
	for field := range structType.Fields() {
		if !field.Anonymous || field.Type.Kind() != reflect.Interface {
			continue
		}
		if field.Type.Implements(iface) {
			fields = append(fields, field)
		}
	}
	return fields
}

type parsedAnnotationGroupBody struct {
	fields []reflect.StructField
	groups []ParsedAnnotationGroup
}

// FindAnnotationGroups returns all non-empty [AnnotationGroup][I] fields (anonymous or blank "_")
// declared on reflectType, recursively extracting their member fields implementing I and any
// nested [AnnotationGroup][I] declarations. Empty groups are ignored as if not declared.
func (this *TypeCache) FindAnnotationGroups[I any](reflectType reflect.Type) ([]ParsedAnnotationGroup, Error) {
	itemIface := reflect.TypeFor[I]()
	if itemIface.Kind() != reflect.Interface {
		return nil, NewError("AnnotationSchemaError", "Annotation group item type must be an interface", "type", itemIface)
	}
	structType, ok := derefStructType(reflectType)
	if !ok {
		return nil, nil
	}
	groupIface := reflect.TypeFor[AnnotationGroup[I]]()
	allIface := reflect.TypeFor[All[I]]()
	anyIface := reflect.TypeFor[Any[I]]()

	var groups []ParsedAnnotationGroup
	visiting := map[reflect.Type]struct{}{structType: {}}
	memo := map[reflect.Type]parsedAnnotationGroupBody{}
	for field := range structType.Fields() {
		if (!field.Anonymous && field.Name != "_") || field.Type.Kind() != reflect.Interface {
			continue
		}
		if !field.Type.Implements(groupIface) {
			continue
		}
		parsed, ok, err := parseAnnotationGroup(&field, groupIface, allIface, anyIface, itemIface, visiting, memo)
		if err != nil {
			return nil, err
		}
		if ok {
			groups = append(groups, *parsed)
		}
	}
	return groups, nil
}

func parseAnnotationGroup(
	field *reflect.StructField,
	groupIface, allIface, anyIface, itemIface reflect.Type,
	visiting map[reflect.Type]struct{},
	memo map[reflect.Type]parsedAnnotationGroupBody,
) (*ParsedAnnotationGroup, bool, Error) {
	if field.Tag != "" {
		return nil, false, NewError("AnnotationTagError", "Annotation group does not support struct tags", "annotation", field.Type.String(), "tag", string(field.Tag))
	}

	isAll := field.Type.Implements(allIface)
	isAny := field.Type.Implements(anyIface)
	if isAll == isAny {
		return nil, false, NewError("AnnotationSchemaError", "Annotation group must implement exactly one of All or Any", "annotation", field.Type.String())
	}

	modes := AnnotationGroupMode{}.New()
	mode := modes.ALL
	if isAny {
		mode = modes.ANY
	}

	m, ok := field.Type.MethodByName("_Group")
	if !ok || m.Type.NumIn() != 1 || m.Type.NumOut() != 0 {
		return nil, false, NewError("AnnotationSchemaError", "Annotation group must declare _Group(T)", "annotation", field.Type.String())
	}

	groupStruct := m.Type.In(0)
	if groupStruct.Kind() != reflect.Struct {
		return nil, false, NewError("AnnotationSchemaError", "Annotation group type argument must be a struct", "annotation", field.Type.String(), "type", groupStruct.String())
	}

	if _, seen := visiting[groupStruct]; seen {
		return nil, false, NewError("AnnotationSchemaError", "Cyclic annotation group detected", "annotation", field.Type.String(), "type", groupStruct.String())
	}

	if body, cached := memo[groupStruct]; cached {
		if len(body.fields) == 0 && len(body.groups) == 0 {
			return nil, false, nil
		}
		return &ParsedAnnotationGroup{
			Mode:      mode,
			Field:     *field,
			GroupType: groupStruct,
			Fields:    body.fields,
			Groups:    body.groups,
		}, true, nil
	}

	visiting[groupStruct] = struct{}{}
	defer delete(visiting, groupStruct)

	var memberFields []reflect.StructField
	var nestedGroups []ParsedAnnotationGroup

	for cf := range groupStruct.Fields() {
		if cf.Type.Kind() == reflect.Interface && cf.Type.Implements(groupIface) {
			nested, nonEmpty, err := parseAnnotationGroup(&cf, groupIface, allIface, anyIface, itemIface, visiting, memo)
			if err != nil {
				return nil, false, err
			}
			if nonEmpty {
				nestedGroups = append(nestedGroups, *nested)
			}
			continue
		}
		if cf.Type.Kind() == reflect.Interface && cf.Type.Implements(itemIface) {
			memberFields = append(memberFields, cf)
			continue
		}
		return nil, false, NewError("AnnotationSchemaError", "Unsupported field in annotation group", "annotation", field.Type.String(), "field", cf.Name, "type", cf.Type.String())
	}

	memo[groupStruct] = parsedAnnotationGroupBody{
		fields: memberFields,
		groups: nestedGroups,
	}

	if len(memberFields) == 0 && len(nestedGroups) == 0 {
		return nil, false, nil
	}

	return &ParsedAnnotationGroup{
		Mode:      mode,
		Field:     *field,
		GroupType: groupStruct,
		Fields:    memberFields,
		Groups:    nestedGroups,
	}, true, nil
}

// Schema returns the cached [AnnotationSchema] for annotation interface A.
func (this *TypeCache) Schema[A any]() (*AnnotationSchema, Error) {
	return this.SchemaFor(reflect.TypeFor[A]())
}

// SchemaFor returns the cached [AnnotationSchema] for annotationType.
func (this *TypeCache) SchemaFor(annotationType reflect.Type) (*AnnotationSchema, Error) {
	if annotationType == nil || annotationType.Kind() != reflect.Interface {
		return nil, NewError("AnnotationSchemaError", "Annotation type must be an interface", "type", annotationType)
	}
	if cached, ok := this.schemas.Load(annotationType); ok {
		return cached.(*AnnotationSchema), nil
	}

	schema, err := buildAnnotationSchema(annotationType)
	if err != nil {
		return nil, err
	}
	actual, _ := this.schemas.LoadOrStore(annotationType, schema)
	return actual.(*AnnotationSchema), nil
}

// Parse finds the exact embedded annotation A on reflectType and parses its struct tags.
// When reflectType does not embed A, it returns an [AnnotationValues] with Present() == false.
func (this *TypeCache) Parse[A any](reflectType reflect.Type) (*AnnotationValues, Error) {
	field := this.FindFieldWithAnnotation[A](reflectType)
	if field == nil {
		return &AnnotationValues{}, nil
	}
	return this.ParseField(field)
}

// ParseForInterface finds the first embedded interface field implementing I on reflectType
// and parses its struct tags against that field's interface schema.
// When no matching field is found, it returns an [AnnotationValues] with Present() == false.
func (this *TypeCache) ParseForInterface[I any](reflectType reflect.Type) (*AnnotationValues, Error) {
	field := this.FindFieldForInterface[I](reflectType)
	if field == nil {
		return &AnnotationValues{}, nil
	}
	return this.ParseField(field)
}

// ParseField parses field.Tag using field.Type as the annotation interface schema.
// When field is nil, it returns an [AnnotationValues] with Present() == false.
func (this *TypeCache) ParseField(field *reflect.StructField) (*AnnotationValues, Error) {
	if field == nil {
		return &AnnotationValues{}, nil
	}
	schema, err := this.SchemaFor(field.Type)
	if err != nil {
		return nil, err
	}
	if len(schema.Properties) == 0 && field.Tag != "" {
		return nil, NewError("AnnotationTagError", "Annotation does not support struct tags", "annotation", field.Type.Name(), "tag", string(field.Tag))
	}

	entries, err := parseStructTagEntries(field.Tag)
	if err != nil {
		return nil, err
	}

	values := make(map[string]any, len(entries))
	raw := make(map[string]string, len(entries))
	seen := make(map[string]string, len(entries))

	for _, entry := range entries {
		canonical, ok := schema.AliasIndex[entry.key]
		if !ok {
			return nil, NewError("AnnotationTagError", "Unsupported struct tag on annotation", "annotation", field.Type.Name(), "key", entry.key)
		}
		if prevKey, dup := seen[canonical]; dup {
			return nil, NewError("AnnotationTagError", "Duplicate or conflicting struct tag on annotation", "annotation", field.Type.Name(), "property", canonical, "first", prevKey, "second", entry.key)
		}
		seen[canonical] = entry.key

		resolved, err := this.ResolveTagValue(entry.value)
		if err != nil {
			return nil, err
		}

		spec := schema.Properties[canonical]
		converted, convErr := utils.ConvertFromString(resolved, spec.Type)
		if convErr != nil {
			return nil, NewError("AnnotationTagError", "Failed to convert struct tag value", "annotation", field.Type.Name(), "property", canonical, "value", resolved, "type", spec.Type.String(), "cause", convErr.Error())
		}

		values[canonical] = converted.Interface()
		raw[canonical] = resolved
	}

	return &AnnotationValues{
		schema:  schema,
		values:  values,
		raw:     raw,
		present: true,
	}, nil
}

func buildAnnotationSchema(annotationType reflect.Type) (*AnnotationSchema, Error) {
	properties := map[string]AnnotationPropertySpec{}
	aliasIndex := map[string]string{}

	for m := range annotationType.Methods() {
		if m.IsExported() || !strings.HasPrefix(m.Name, "_") || m.Name == "_" {
			continue
		}
		if m.Type.NumIn() != 0 || m.Type.NumOut() != 1 {
			continue
		}

		parts := strings.Split(strings.TrimPrefix(m.Name, "_"), "_")
		if slices.Contains(parts, "") {
			return nil, NewError("AnnotationSchemaError", "Invalid annotation property method name", "annotation", annotationType.Name(), "method", m.Name)
		}

		canonical := parts[0]
		aliases := make([]string, len(parts)-1)
		copy(aliases, parts[1:])

		for _, key := range parts {
			if existing, dup := aliasIndex[key]; dup {
				return nil, NewError("AnnotationSchemaError", "Duplicate annotation tag key", "annotation", annotationType.Name(), "key", key, "existing", existing, "property", canonical)
			}
			aliasIndex[key] = canonical
		}

		properties[canonical] = AnnotationPropertySpec{
			Name:    canonical,
			Aliases: aliases,
			Type:    m.Type.Out(0),
		}
	}

	if len(properties) == 1 {
		for canonical, spec := range properties {
			if _, exists := aliasIndex["_"]; !exists {
				spec.Aliases = append(spec.Aliases, "_")
				properties[canonical] = spec
				aliasIndex["_"] = canonical
			}
		}
	}

	return &AnnotationSchema{
		Type:       annotationType,
		Properties: properties,
		AliasIndex: aliasIndex,
	}, nil
}

type structTagEntry struct {
	key   string
	value string
}

func parseStructTagEntries(tag reflect.StructTag) ([]structTagEntry, Error) {
	s := string(tag)
	var entries []structTagEntry

	for s != "" {
		i := 0
		for i < len(s) && s[i] == ' ' {
			i++
		}
		s = s[i:]
		if s == "" {
			break
		}

		// Scan key up to ':', rejecting spaces, quotes, and control characters.
		i = 0
		for i < len(s) && s[i] > ' ' && s[i] != ':' && s[i] != '"' && s[i] != 0x7f {
			i++
		}
		if i == 0 || i+1 >= len(s) || s[i] != ':' || s[i+1] != '"' {
			return nil, NewError("AnnotationTagError", "Invalid struct tag syntax", "tag", string(tag))
		}
		key := s[:i]
		s = s[i+1:]

		// Scan quoted value respecting backslash escapes.
		i = 1
		for i < len(s) && s[i] != '"' {
			if s[i] == '\\' {
				i++
			}
			i++
		}
		if i >= len(s) {
			return nil, NewError("AnnotationTagError", "Invalid struct tag syntax", "tag", string(tag))
		}
		qvalue := s[:i+1]
		s = s[i+1:]

		if s != "" && s[0] != ' ' {
			return nil, NewError("AnnotationTagError", "Invalid struct tag syntax", "tag", string(tag))
		}

		value, err := strconv.Unquote(qvalue)
		if err != nil {
			return nil, NewError("AnnotationTagError", "Invalid struct tag syntax", "tag", string(tag), "cause", err.Error())
		}

		entries = append(entries, structTagEntry{
			key:   key,
			value: value,
		})
	}

	return entries, nil
}
