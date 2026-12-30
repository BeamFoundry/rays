package core

import (
	"encoding"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/BeamFoundry/rays/internal/services"
	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/locales/en"
	ut "github.com/go-playground/universal-translator"
	"github.com/go-playground/validator/v10"
	entranslations "github.com/go-playground/validator/v10/translations/en"
)

var (
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	byteSliceType       = reflect.TypeFor[[]byte]()
)

// TagConfigProvider resolves configuration keys and configuration subtrees for
// struct-tag placeholder interpolation and direct config object binding.
type TagConfigProvider interface {
	// GetConfigValue returns the string value at path and whether the key existed.
	// Returning a non-nil Error reports a lookup failure distinct from a missing key.
	GetConfigValue(path string) (string, bool, Error)

	// UnmarshalSubConfig unmarshals the map configuration section at path into dst
	// (a non-nil pointer to a struct with exported fields) without running struct validation.
	UnmarshalSubConfig(path string, dst any) Error
}

// TagStructValidator validates a bound annotation target struct.
type TagStructValidator interface {
	ValidateStruct(dst any) Error
}

// WithTagConfigProvider attaches a custom [TagConfigProvider] to a [TypeCache].
func WithTagConfigProvider(provider TagConfigProvider) TypeCacheOption {
	return func(tc *TypeCache) {
		tc.config = provider
	}
}

// WithTagStructValidator attaches a custom [TagStructValidator] to a [TypeCache].
func WithTagStructValidator(v TagStructValidator) TypeCacheOption {
	return func(tc *TypeCache) {
		tc.validator = v
	}
}

// ParsedAtEntry represents a single key=value or bare/single-value entry inside
// an `@` annotation tag.
type ParsedAtEntry struct {
	Key      string
	Value    string
	HasValue bool
}

// ParsedAtAnnotation represents a single annotation parsed from a member `@` struct tag,
// such as `Cache{TTL=2m,CacheNil}`, `Cache${app.cache.users}{TTL=2m}`, or `CacheSkip`.
type ParsedAtAnnotation struct {
	Name       string
	ConfigPath string
	RawBody    string
	Entries    []ParsedAtEntry
	HasBraces  bool
}

type serviceConfigProviderAdapter struct {
	provider services.ConfigProvider
}

func (a serviceConfigProviderAdapter) GetConfigValue(path string) (value string, found bool, err Error) {
	val, lookupErr := a.provider.GetConfigValue(path)
	if lookupErr != nil {
		if errors.Is(lookupErr, services.ErrConfigNotFound) {
			return "", false, nil
		}
		if langErr, ok := errors.AsType[Error](lookupErr); ok {
			return "", false, langErr
		}
		return "", false, NewErrorFrom(lookupErr)
	}
	return val, true, nil
}

func (a serviceConfigProviderAdapter) UnmarshalSubConfig(path string, dst any) Error {
	err := a.provider.UnmarshalSubConfig(path, dst)
	if err != nil {
		if langErr, ok := errors.AsType[Error](err); ok {
			return langErr
		}
		return NewErrorFrom(err)
	}
	return nil
}

type serviceValidatorAdapter struct {
	validator services.StructValidator
}

func (a serviceValidatorAdapter) ValidateStruct(dst any) Error {
	err := a.validator.ValidateStruct(dst)
	if err != nil {
		if langErr, ok := errors.AsType[Error](err); ok {
			return langErr
		}
		return NewError("ValidationError", err.Error())
	}
	return nil
}

type fallbackEnglishValidator struct {
	validate *validator.Validate
	trans    ut.Translator
}

var (
	defaultValidatorOnce sync.Once
	defaultValidatorInst *fallbackEnglishValidator
)

func getFallbackEnglishValidator() TagStructValidator {
	defaultValidatorOnce.Do(func() {
		enLocale := en.New()
		uni := ut.New(enLocale, enLocale)
		trans, _ := uni.GetTranslator("en")
		v := validator.New(validator.WithRequiredStructEnabled())
		v.RegisterTagNameFunc(func(field reflect.StructField) string {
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
		_ = entranslations.RegisterDefaultTranslations(v, trans)
		defaultValidatorInst = &fallbackEnglishValidator{
			validate: v,
			trans:    trans,
		}
	})
	return defaultValidatorInst
}

func (f *fallbackEnglishValidator) ValidateStruct(dst any) Error {
	err := f.validate.Struct(dst)
	if err == nil {
		return nil
	}
	valErrs, ok := errors.AsType[validator.ValidationErrors](err)
	if !ok {
		return NewErrorFrom(err)
	}
	counts := make(map[string]int, len(valErrs))
	for _, fe := range valErrs {
		counts[fe.Field()]++
	}
	translations := make(map[string]string, len(valErrs))
	for _, fe := range valErrs {
		field := fe.Field()
		key := field
		if counts[field] > 1 {
			if _, rel, cut := strings.Cut(fe.Namespace(), "."); cut {
				key = rel
			}
		}
		msg := fe.Translate(f.trans)
		if existing, exists := translations[key]; exists {
			translations[key] = existing + "; " + msg
		} else {
			translations[key] = msg
		}
	}
	keys := slices.Sorted(maps.Keys(translations))
	msgs := make([]string, 0, len(keys))
	for _, k := range keys {
		msgs = append(msgs, translations[k])
	}
	return NewError("ValidationError", strings.Join(msgs, "; "))
}

func (this *TypeCache) activeConfigProvider() TagConfigProvider {
	if this.config != nil {
		return this.config
	}
	return serviceConfigProviderAdapter{provider: services.Get().Config}
}

func (this *TypeCache) activeStructValidator() TagStructValidator {
	if this.validator != nil {
		return this.validator
	}
	if reg := services.Get(); reg != nil && reg.Validator != nil {
		return serviceValidatorAdapter{validator: reg.Validator}
	}
	return getFallbackEnglishValidator()
}

// ResolveTagValue resolves raw annotation tag text using the configured [TagValueResolver]
// (when set) or `${path}` / `${path:default}` configuration placeholder interpolation.
func (this *TypeCache) ResolveTagValue(raw string) (string, Error) {
	if this.resolver != nil {
		return this.resolver(raw)
	}
	return this.resolvePlaceholders(raw)
}

func (this *TypeCache) resolvePlaceholders(raw string) (string, Error) {
	if !strings.Contains(raw, "${") {
		return raw, nil
	}

	provider := this.activeConfigProvider()
	out := make([]byte, 0, len(raw))

	i := 0
	for i < len(raw) {
		rel := strings.Index(raw[i:], "${")
		if rel < 0 {
			out = append(out, raw[i:]...)
			break
		}
		out = append(out, raw[i:i+rel]...)
		start := i + rel + 2

		end, colonIdx, err := scanPlaceholderBody(raw, start)
		if err != nil {
			return "", err
		}

		expr := raw[start:end]
		if expr == "" {
			return "", NewError("AnnotationTagError", "Empty config placeholder", "tag", raw)
		}

		path := expr
		var defVal string
		hasDefault := false
		if colonIdx >= 0 {
			path = raw[start:colonIdx]
			defVal = raw[colonIdx+1 : end]
			hasDefault = true
		}

		if strings.TrimSpace(path) == "" {
			return "", NewError("AnnotationTagError", "Empty config placeholder path", "tag", raw)
		}

		val, found, lookupErr := provider.GetConfigValue(path)
		if lookupErr != nil {
			return "", lookupErr
		}
		switch {
		case found:
			out = append(out, val...)
		case hasDefault:
			out = append(out, defVal...)
		default:
			return "", NewError("AnnotationTagError", "Configuration key not found for placeholder", "key", path)
		}

		i = end + 1
	}

	return string(out), nil
}

// scanPlaceholderBody scans from the byte right after `${` to the matching `}`,
// returning the index of `}` and the index of the first `:` outside `[...]` brackets (or -1).
func scanPlaceholderBody(raw string, start int) (endIdx, colonIdx int, err Error) {
	colonIdx = -1
	inBracket := false
	for i := start; i < len(raw); i++ {
		c := raw[i]
		if colonIdx < 0 {
			if inBracket && c == '\\' && i+1 < len(raw) {
				next := raw[i+1]
				if next == '[' || next == ']' || next == '\\' {
					i++
					continue
				}
			}
			if c == '[' {
				inBracket = true
				continue
			}
			if c == ']' {
				inBracket = false
				continue
			}
			if c == ':' && !inBracket {
				colonIdx = i
				continue
			}
		}
		if c == '}' {
			if inBracket {
				return -1, -1, NewError("AnnotationTagError", "Unclosed '[' in config placeholder", "tag", raw)
			}
			return i, colonIdx, nil
		}
	}
	return -1, -1, NewError("AnnotationTagError", "Unclosed config placeholder", "tag", raw)
}

func isWholeConfigObjectPlaceholder(s string) bool {
	if !strings.HasPrefix(s, "${") || !strings.HasSuffix(s, "}") {
		return false
	}
	end, colonIdx, err := scanPlaceholderBody(s, 2)
	return err == nil && end == len(s)-1 && colonIdx < 0
}

// ParseAtTagRaw parses a member `@` struct-tag value into [ParsedAtAnnotation] definitions
// while preserving each annotation's raw `{...}` body verbatim (without running strict
// key=value entry validation on the body). Call [ParseAtEntries] on `RawBody` for
// annotations that expect typed key=value entries.
func ParseAtTagRaw(raw string) ([]ParsedAtAnnotation, Error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}

	var result []ParsedAtAnnotation
	i := 0
	for i < len(s) {
		// Parse annotation name: leading letter followed by letters, digits, or '_'.
		nameStart := i
		if !isIdentStart(s[i]) {
			return nil, NewError("AnnotationTagError", "Invalid annotation name in @ tag", "tag", raw)
		}
		i++
		for i < len(s) && isIdentPart(s[i]) {
			i++
		}
		anno := ParsedAtAnnotation{
			Name: s[nameStart:i],
		}

		// Optional direct config object placeholder `${config.path}`.
		if i+1 < len(s) && s[i] == '$' && s[i+1] == '{' {
			end, colonIdx, err := scanPlaceholderBody(s, i+2)
			if err != nil {
				return nil, err
			}
			if colonIdx >= 0 {
				return nil, NewError("AnnotationTagError", "Direct config object placeholder does not support default values", "tag", raw)
			}
			path := strings.TrimSpace(s[i+2 : end])
			if path == "" {
				return nil, NewError("AnnotationTagError", "Empty config placeholder in @ tag", "tag", raw)
			}
			anno.ConfigPath = path
			i = end + 1
		}

		// Optional `{...}` argument block (scanned opaquely to preserve literal payloads).
		if i < len(s) && s[i] == '{' {
			anno.HasBraces = true
			body, nextIdx, err := scanBalancedBraceBody(s, i+1)
			if err != nil {
				return nil, err
			}
			anno.RawBody = body
			i = nextIdx
		}

		result = append(result, anno)

		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] != ',' {
			return nil, NewError("AnnotationTagError", "Expected ',' between annotations in @ tag", "tag", raw)
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, NewError("AnnotationTagError", "Trailing comma in @ tag", "tag", raw)
		}
	}

	return result, nil
}

// ParseAtEntries parses the comma-separated key=value or bare entries inside an `@`
// annotation's `{...}` body (e.g. `TTL=2m,CacheNil=true` or `GroupBy=Server`).
func ParseAtEntries(rawBody string) ([]ParsedAtEntry, Error) {
	s := strings.TrimLeft(rawBody, " \t\r\n")
	if s == "" {
		return nil, nil
	}
	return scanAtEntries(s)
}

// ParseAtTag parses a member `@` struct-tag value (e.g. `Cache{TTL=2m,CacheNil},CacheSkip`
// or `Cache${app.cache.users}{TTL=2m}`) into a slice of [ParsedAtAnnotation] definitions,
// strictly validating all `{...}` entry blocks.
func ParseAtTag(raw string) ([]ParsedAtAnnotation, Error) {
	result, err := ParseAtTagRaw(raw)
	if err != nil {
		return nil, err
	}
	for i := range result {
		if !result[i].HasBraces {
			continue
		}
		entries, entryErr := ParseAtEntries(result[i].RawBody)
		if entryErr != nil {
			return nil, entryErr
		}
		result[i].Entries = entries
	}
	return result, nil
}

// ParseStructAtTag parses an `@` struct-tag value placed directly on an embedded struct marker
// interface (e.g. `Name=users,TTL=5m`, `${config.cache}`, or `${config.cache},TTL=5m`).
func ParseStructAtTag(raw string) (string, []ParsedAtEntry, Error) {
	s := strings.TrimLeft(raw, " \t\r\n")
	if s == "" {
		return "", nil, nil
	}

	entries, err := scanAtEntries(s)
	if err != nil {
		return "", nil, err
	}

	var configPath string
	var result []ParsedAtEntry
	for _, entry := range entries {
		if !entry.HasValue && isWholeConfigObjectPlaceholder(entry.Value) {
			inner := strings.TrimSpace(entry.Value[2 : len(entry.Value)-1])
			if inner == "" {
				return "", nil, NewError("AnnotationTagError", "Empty config placeholder in @ tag", "tag", raw)
			}
			if configPath != "" {
				return "", nil, NewError("AnnotationTagError", "Multiple config object placeholders in @ tag", "tag", raw)
			}
			configPath = inner
			continue
		}
		result = append(result, entry)
	}
	return configPath, result, nil
}

func isIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9') || b == '_'
}

func scanBalancedBraceBody(s string, start int) (body string, nextIdx int, err Error) {
	i := start
	braceDepth := 0
	placeholderDepth := 0
	inSingleQuote := false
	allowQuote := true
	seenEq := false

	for i < len(s) {
		c := s[i]
		if inSingleQuote {
			if c == '\\' {
				if i+1 >= len(s) {
					return "", -1, NewError("AnnotationTagError", "Trailing escape in quoted @ tag value", "tag", s)
				}
				i += 2
				continue
			}
			if c == '\'' {
				inSingleQuote = false
				allowQuote = false
			}
			i++
			continue
		}

		if placeholderDepth == 0 {
			switch c {
			case '{':
				braceDepth++
				allowQuote = false
				i++
				continue
			case '}':
				if braceDepth == 0 {
					return s[start:i], i + 1, nil
				}
				braceDepth--
				allowQuote = false
				i++
				continue
			case '\\':
				if i+1 >= len(s) {
					return "", -1, NewError("AnnotationTagError", "Trailing escape in @ tag", "tag", s)
				}
				allowQuote = false
				i += 2
				continue
			case '\'':
				if allowQuote {
					inSingleQuote = true
					i++
					continue
				}
			case ',':
				allowQuote = true
				seenEq = false
				i++
				continue
			case '=':
				if !seenEq {
					seenEq = true
					allowQuote = true
				} else {
					allowQuote = false
				}
				i++
				continue
			case ' ', '\t':
				i++
				continue
			}
		}

		if c == '$' && i+1 < len(s) && s[i+1] == '{' {
			placeholderDepth++
			allowQuote = false
			i += 2
			continue
		}
		if c == '}' && placeholderDepth > 0 {
			placeholderDepth--
			i++
			continue
		}

		allowQuote = false
		i++
	}

	if inSingleQuote {
		return "", -1, NewError("AnnotationTagError", "Unclosed single-quoted value in @ tag", "tag", s)
	}
	return "", -1, NewError("AnnotationTagError", "Unclosed '{' in @ tag", "tag", s)
}

func scanAtEntries(s string) ([]ParsedAtEntry, Error) {
	i := 0
	var entries []ParsedAtEntry
	for {
		entry, nextIdx, err := scanSingleAtEntry(s, i)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		i = nextIdx

		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return entries, nil
		}

		if s[i] != ',' {
			return nil, NewError("AnnotationTagError", "Expected ',' between entries in @ tag", "tag", s)
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, NewError("AnnotationTagError", "Trailing comma in @ tag", "tag", s)
		}
	}
}

func scanSingleAtEntry(s string, start int) (ParsedAtEntry, int, Error) {
	i := start
	if s[i] == ',' {
		return ParsedAtEntry{}, -1, NewError("AnnotationTagError", "Empty entry in @ tag", "tag", s)
	}

	// Single-quoted standalone value (e.g. `@:"Anno{'a,b'}"`).
	if s[i] == '\'' {
		val, nextIdx, err := scanSingleQuotedValue(s, i)
		if err != nil {
			return ParsedAtEntry{}, -1, err
		}
		return ParsedAtEntry{Value: val, HasValue: false}, nextIdx, nil
	}

	// Scan up to top-level '=' or ',' (respecting `${...}` placeholders and backslash escapes).
	buf := make([]byte, 0, len(s)-i)
	placeholderDepth := 0
	for i < len(s) {
		c := s[i]
		if placeholderDepth == 0 {
			if c == '=' {
				key := strings.TrimSpace(string(buf))
				if key == "" {
					return ParsedAtEntry{}, -1, NewError("AnnotationTagError", "Empty key in @ tag", "tag", s)
				}
				val, nextIdx, err := scanAtEntryValue(s, i+1)
				if err != nil {
					return ParsedAtEntry{}, -1, err
				}
				return ParsedAtEntry{Key: key, Value: val, HasValue: true}, nextIdx, nil
			}
			if c == ',' {
				break
			}
			if c == '\\' {
				if i+1 >= len(s) {
					return ParsedAtEntry{}, -1, NewError("AnnotationTagError", "Trailing escape in @ tag", "tag", s)
				}
				buf = append(buf, s[i+1])
				i += 2
				continue
			}
		}

		if c == '$' && i+1 < len(s) && s[i+1] == '{' {
			placeholderDepth++
			buf = append(buf, '$', '{')
			i += 2
			continue
		}
		if c == '}' && placeholderDepth > 0 {
			placeholderDepth--
			buf = append(buf, c)
			i++
			continue
		}

		buf = append(buf, c)
		i++
	}

	if placeholderDepth > 0 {
		return ParsedAtEntry{}, -1, NewError("AnnotationTagError", "Unclosed config placeholder in @ tag", "tag", s)
	}
	val := strings.TrimSpace(string(buf))
	if val == "" {
		return ParsedAtEntry{}, -1, NewError("AnnotationTagError", "Empty entry in @ tag", "tag", s)
	}
	return ParsedAtEntry{Value: val, HasValue: false}, i, nil
}

func scanAtEntryValue(s string, start int) (value string, nextIdx int, err Error) {
	i := start
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) && s[i] == '\'' {
		return scanSingleQuotedValue(s, i)
	}

	buf := make([]byte, 0, len(s)-i)
	placeholderDepth := 0
	for i < len(s) {
		c := s[i]
		if placeholderDepth == 0 {
			if c == ',' {
				break
			}
			if c == '\\' {
				if i+1 >= len(s) {
					return "", -1, NewError("AnnotationTagError", "Trailing escape in @ tag", "tag", s)
				}
				buf = append(buf, s[i+1])
				i += 2
				continue
			}
		}

		if c == '$' && i+1 < len(s) && s[i+1] == '{' {
			placeholderDepth++
			buf = append(buf, '$', '{')
			i += 2
			continue
		}
		if c == '}' && placeholderDepth > 0 {
			placeholderDepth--
			buf = append(buf, c)
			i++
			continue
		}

		buf = append(buf, c)
		i++
	}

	if placeholderDepth > 0 {
		return "", -1, NewError("AnnotationTagError", "Unclosed config placeholder in @ tag", "tag", s)
	}
	return strings.TrimSpace(string(buf)), i, nil
}

func scanSingleQuotedValue(s string, start int) (value string, nextIdx int, err Error) {
	buf := make([]byte, 0, len(s)-start)
	i := start + 1
	for i < len(s) {
		c := s[i]
		if c == '\\' {
			if i+1 >= len(s) {
				return "", -1, NewError("AnnotationTagError", "Trailing escape in quoted @ tag value", "tag", s)
			}
			buf = append(buf, s[i+1])
			i += 2
			continue
		}
		if c == '\'' {
			return string(buf), i + 1, nil
		}
		buf = append(buf, c)
		i++
	}
	return "", -1, NewError("AnnotationTagError", "Unclosed single-quoted value in @ tag", "tag", s)
}

type bindingStructSchema struct {
	structType   reflect.Type
	keyToField   map[string]int
	defaultField int // -1 when none
}

func (this *TypeCache) bindingSchemaFor(structType reflect.Type) (*bindingStructSchema, Error) {
	if cached, ok := this.bindingSchemas.Load(structType); ok {
		return cached.(*bindingStructSchema), nil
	}

	if err := ensureExportedRootStruct(structType); err != nil {
		return nil, err
	}

	keyToField := make(map[string]int, structType.NumField())
	defaultField := -1

	for i := range structType.NumField() {
		f := structType.Field(i)
		if prev, exists := keyToField[f.Name]; exists {
			return nil, NewError("AnnotationSchemaError", "Duplicate annotation target key", "struct", structType.String(), "key", f.Name, "first", structType.Field(prev).Name, "second", f.Name)
		}
		keyToField[f.Name] = i

		if aliasTag, ok := f.Tag.Lookup("alias"); ok {
			for rawAlias := range strings.SplitSeq(aliasTag, ",") {
				alias := strings.TrimSpace(rawAlias)
				if alias == "" {
					continue
				}
				if alias == "_" {
					if defaultField >= 0 && defaultField != i {
						return nil, NewError("AnnotationSchemaError", "Multiple default '_' aliases on binding target struct", "struct", structType.String())
					}
					defaultField = i
					continue
				}
				if prev, exists := keyToField[alias]; exists {
					return nil, NewError("AnnotationSchemaError", "Duplicate annotation alias on binding target struct", "struct", structType.String(), "alias", alias, "first", structType.Field(prev).Name, "second", f.Name)
				}
				keyToField[alias] = i
			}
		}
	}

	if defaultField < 0 && structType.NumField() == 1 {
		defaultField = 0
	}

	schema := &bindingStructSchema{
		structType:   structType,
		keyToField:   keyToField,
		defaultField: defaultField,
	}
	actual, _ := this.bindingSchemas.LoadOrStore(structType, schema)
	return actual.(*bindingStructSchema), nil
}

func isLeafTextUnmarshaler(t reflect.Type) bool {
	if t.Implements(textUnmarshalerType) {
		return true
	}
	if t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(textUnmarshalerType) {
		return true
	}
	return false
}

func ensureExportedRootStruct(t reflect.Type) Error {
	visited := map[reflect.Type]bool{t: true}
	for f := range t.Fields() {
		if !f.IsExported() {
			return NewError("AnnotationSchemaError", "Binding target struct must only contain exported fields", "struct", t.String(), "field", f.Name)
		}
		if err := ensureExportedStructType(f.Type, visited); err != nil {
			return err
		}
	}
	return nil
}

func ensureExportedStructType(t reflect.Type, visited map[reflect.Type]bool) Error {
	if t == nil || isLeafTextUnmarshaler(t) {
		return nil
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		if visited[t] {
			return nil
		}
		visited[t] = true
		return ensureExportedStructType(t.Elem(), visited)
	case reflect.Map:
		if visited[t] {
			return nil
		}
		visited[t] = true
		if err := ensureExportedStructType(t.Key(), visited); err != nil {
			return err
		}
		return ensureExportedStructType(t.Elem(), visited)
	case reflect.Struct:
		if visited[t] {
			return nil
		}
		visited[t] = true
		for f := range t.Fields() {
			if !f.IsExported() {
				return NewError("AnnotationSchemaError", "Binding target struct must only contain exported fields", "struct", t.String(), "field", f.Name)
			}
			if err := ensureExportedStructType(f.Type, visited); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

func isBoolFieldType(t reflect.Type) bool {
	return t.Kind() == reflect.Bool || (t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Bool)
}

func boolValueForType(v bool, t reflect.Type) reflect.Value {
	if t.Kind() == reflect.Pointer {
		ptr := reflect.New(t.Elem())
		ptr.Elem().Set(reflect.ValueOf(v).Convert(t.Elem()))
		return ptr
	}
	return reflect.ValueOf(v).Convert(t)
}

func convertTagString(raw string, targetType reflect.Type) (reflect.Value, Error) {
	return convertTagStringVisited(raw, targetType, nil)
}

func convertTagStringVisited(raw string, targetType reflect.Type, seen map[reflect.Type]bool) (reflect.Value, Error) {
	if targetType == byteSliceType {
		return utils.ConvertFromString(raw, targetType)
	}
	if targetType.Kind() == reflect.Pointer {
		if targetType.Implements(textUnmarshalerType) {
			return utils.ConvertFromString(raw, targetType)
		}
		if seen[targetType] {
			return reflect.Value{}, NewError("AnnotationConversionError", "Recursive type cannot be converted from tag string", "type", targetType.String())
		}
		if seen == nil {
			seen = map[reflect.Type]bool{}
		}
		seen[targetType] = true
		defer delete(seen, targetType)
		elemVal, err := convertTagStringVisited(raw, targetType.Elem(), seen)
		if err != nil {
			return reflect.Value{}, err
		}
		ptr := reflect.New(targetType.Elem())
		ptr.Elem().Set(elemVal)
		return ptr, nil
	}
	if targetType.Kind() == reflect.Slice {
		if reflect.PointerTo(targetType).Implements(textUnmarshalerType) {
			return utils.ConvertFromString(raw, targetType)
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return reflect.MakeSlice(targetType, 0, 0), nil
		}
		if seen[targetType] {
			return reflect.Value{}, NewError("AnnotationConversionError", "Recursive type cannot be converted from tag string", "type", targetType.String())
		}
		if seen == nil {
			seen = map[reflect.Type]bool{}
		}
		seen[targetType] = true
		defer delete(seen, targetType)
		parts := strings.Split(raw, ",")
		slice := reflect.MakeSlice(targetType, 0, len(parts))
		for _, part := range parts {
			elemVal, err := convertTagStringVisited(strings.TrimSpace(part), targetType.Elem(), seen)
			if err != nil {
				return reflect.Value{}, err
			}
			slice = reflect.Append(slice, elemVal)
		}
		return slice, nil
	}
	return utils.ConvertFromString(raw, targetType)
}

func (this *TypeCache) validateSingleTarget(dst any) (*bindingStructSchema, Error) {
	val := reflect.ValueOf(dst)
	if val.Kind() != reflect.Pointer || val.IsNil() || val.Elem().Kind() != reflect.Struct {
		return nil, NewError("AnnotationSchemaError", "Binding target must be a non-nil pointer to a struct")
	}
	return this.bindingSchemaFor(val.Elem().Type())
}

type memberTargetKind int

const (
	memberTargetMarkerOnly memberTargetKind = iota
	memberTargetStruct
	memberTargetSliceOfStructs
	memberTargetSliceOfStructPtrs
)

func (this *TypeCache) validateMemberTarget(dst any) (memberTargetKind, *bindingStructSchema, Error) {
	if dst == nil {
		return memberTargetMarkerOnly, nil, nil
	}
	val := reflect.ValueOf(dst)
	if val.Kind() != reflect.Pointer || val.IsNil() {
		return memberTargetMarkerOnly, nil, NewError("AnnotationSchemaError", "Binding target must be nil, a pointer to a struct, or a pointer to a slice of structs")
	}
	elem := val.Elem()
	switch elem.Kind() {
	case reflect.Struct:
		schema, err := this.bindingSchemaFor(elem.Type())
		return memberTargetStruct, schema, err
	case reflect.Slice:
		sliceElem := elem.Type().Elem()
		if sliceElem.Kind() == reflect.Struct {
			schema, err := this.bindingSchemaFor(sliceElem)
			return memberTargetSliceOfStructs, schema, err
		}
		if sliceElem.Kind() == reflect.Pointer && sliceElem.Elem().Kind() == reflect.Struct {
			schema, err := this.bindingSchemaFor(sliceElem.Elem())
			return memberTargetSliceOfStructPtrs, schema, err
		}
		return memberTargetMarkerOnly, nil, NewError("AnnotationSchemaError", "Slice binding target element must be a struct or pointer to struct")
	default:
		return memberTargetMarkerOnly, nil, NewError("AnnotationSchemaError", "Binding target must be nil, a pointer to a struct, or a pointer to a slice of structs")
	}
}

func (this *TypeCache) applyEntriesToStruct(
	annotationName string,
	schema *bindingStructSchema,
	dstVal reflect.Value,
	entries []ParsedAtEntry,
	seen map[int]string,
) Error {
	for _, entry := range entries {
		var fieldIdx int
		var sourceKey string

		if entry.HasValue {
			idx, ok := schema.keyToField[entry.Key]
			if !ok {
				return NewError("AnnotationTagError", "Unsupported annotation key", "annotation", annotationName, "key", entry.Key)
			}
			fieldIdx = idx
			sourceKey = entry.Key
		} else {
			if idx, ok := schema.keyToField[entry.Value]; ok {
				field := schema.structType.Field(idx)
				if isBoolFieldType(field.Type) {
					if prev, dup := seen[idx]; dup {
						return NewError("AnnotationTagError", "Duplicate or conflicting annotation key", "annotation", annotationName, "property", field.Name, "first", prev, "second", entry.Value)
					}
					seen[idx] = entry.Value
					dstVal.Field(idx).Set(boolValueForType(true, field.Type))
					continue
				}
				if schema.defaultField < 0 {
					return NewError("AnnotationTagError", "Missing value for non-boolean annotation key", "annotation", annotationName, "key", entry.Value)
				}
			}
			if schema.defaultField < 0 {
				return NewError("AnnotationTagError", "Unsupported annotation entry", "annotation", annotationName, "entry", entry.Value)
			}
			fieldIdx = schema.defaultField
			sourceKey = "_"
		}

		field := schema.structType.Field(fieldIdx)
		if prev, dup := seen[fieldIdx]; dup {
			return NewError("AnnotationTagError", "Duplicate or conflicting annotation key", "annotation", annotationName, "property", field.Name, "first", prev, "second", sourceKey)
		}
		seen[fieldIdx] = sourceKey

		resolved, err := this.ResolveTagValue(entry.Value)
		if err != nil {
			return err
		}

		if isBoolFieldType(field.Type) && strings.TrimSpace(resolved) == "" {
			dstVal.Field(fieldIdx).Set(boolValueForType(true, field.Type))
			continue
		}

		converted, convErr := convertTagString(resolved, field.Type)
		if convErr != nil {
			return this.tagConversionError("Failed to convert annotation value", annotationName, field.Name, entry.Value, resolved, field.Type, convErr)
		}
		dstVal.Field(fieldIdx).Set(converted)
	}
	return nil
}

func (this *TypeCache) isDynamicTagValue(raw string) bool {
	return this.resolver != nil || strings.Contains(raw, "${")
}

func (this *TypeCache) tagConversionError(
	message, annotation, property, rawValue, resolvedValue string,
	targetType reflect.Type,
	convErr Error,
) Error {
	if this.isDynamicTagValue(rawValue) {
		return NewError(
			"AnnotationTagError",
			message,
			"annotation", annotation,
			"property", property,
			"tag", rawValue,
			"type", targetType.String(),
		)
	}
	return NewError(
		"AnnotationTagError",
		message,
		"annotation", annotation,
		"property", property,
		"value", resolvedValue,
		"type", targetType.String(),
		"cause", convErr.Error(),
	)
}

func (this *TypeCache) bindToStruct(
	annotationName string,
	schema *bindingStructSchema,
	dst any,
	configPath string,
	entries []ParsedAtEntry,
) Error {
	if configPath != "" {
		if err := this.activeConfigProvider().UnmarshalSubConfig(configPath, dst); err != nil {
			return err
		}
	}

	seen := make(map[int]string, len(entries))
	dstVal := reflect.ValueOf(dst).Elem()
	if err := this.applyEntriesToStruct(annotationName, schema, dstVal, entries, seen); err != nil {
		return err
	}

	return this.activeStructValidator().ValidateStruct(dst)
}

// BindAnnotation finds the exact embedded marker annotation A on reflectType and binds
// its struct tags (direct Go tags, `@:"..."` shorthand, and/or `${config.path}` config
// objects) into dst, then validates dst via the active [TagStructValidator].
//
// Returns (false, nil) when A is not embedded on reflectType. When dst is nil, performs
// a marker-only presence check and rejects any tags on the embedded field.
func (this *TypeCache) BindAnnotation[A any](reflectType reflect.Type, dst any) (bool, Error) {
	if dst != nil {
		if _, err := this.validateSingleTarget(dst); err != nil {
			return false, err
		}
	}
	field := this.FindFieldWithAnnotation[A](reflectType)
	if field == nil {
		return false, nil
	}
	return this.BindField(field, dst)
}

// BindAnnotationForInterface finds the first embedded marker interface implementing I on
// reflectType and binds its struct tags into dst, then validates dst via the active
// [TagStructValidator].
//
// Returns (false, nil) when no matching marker interface is embedded on reflectType.
func (this *TypeCache) BindAnnotationForInterface[I any](reflectType reflect.Type, dst any) (bool, Error) {
	if dst != nil {
		if _, err := this.validateSingleTarget(dst); err != nil {
			return false, err
		}
	}
	field := this.FindFieldForInterface[I](reflectType)
	if field == nil {
		return false, nil
	}
	return this.BindField(field, dst)
}

// BindField binds the struct tags on an embedded annotation field into dst (supporting
// direct Go struct tags, `@:"..."` shorthand, and `${config.path}` direct config object
// binding) and validates dst via the active [TagStructValidator].
//
// Returns (false, nil) when field is nil. When dst is nil, verifies the field carries no tags.
func (this *TypeCache) BindField(field *reflect.StructField, dst any) (bool, Error) {
	var schema *bindingStructSchema
	if dst != nil {
		var err Error
		schema, err = this.validateSingleTarget(dst)
		if err != nil {
			return false, err
		}
	}
	if field == nil {
		return false, nil
	}

	annoName := field.Name
	if field.Type != nil && field.Type.Name() != "" {
		annoName = field.Type.Name()
	}

	if dst == nil {
		if field.Tag != "" {
			return true, NewError("AnnotationTagError", "Annotation does not accept struct tags", "annotation", annoName, "tag", string(field.Tag))
		}
		return true, nil
	}

	rawEntries, err := parseStructTagEntries(field.Tag)
	if err != nil {
		return true, err
	}

	var atRaw string
	hasAt := false
	directEntries := make([]ParsedAtEntry, 0, len(rawEntries))
	for _, entry := range rawEntries {
		if entry.key == "@" {
			if hasAt {
				return true, NewError("AnnotationTagError", "Duplicate @ tag on annotation", "annotation", annoName)
			}
			hasAt = true
			atRaw = entry.value
			continue
		}
		directEntries = append(directEntries, ParsedAtEntry{
			Key:      entry.key,
			Value:    entry.value,
			HasValue: true,
		})
	}

	var configPath string
	var combinedEntries []ParsedAtEntry
	if hasAt {
		var atEntries []ParsedAtEntry
		configPath, atEntries, err = ParseStructAtTag(atRaw)
		if err != nil {
			return true, err
		}
		combinedEntries = append(combinedEntries, atEntries...)
	}
	combinedEntries = append(combinedEntries, directEntries...)

	if err := this.bindToStruct(annoName, schema, dst, configPath, combinedEntries); err != nil {
		return true, err
	}
	return true, nil
}

// BindMember parses the `@` struct tag on a struct member field, finds annotation `name`,
// binds it into dst, and validates dst via the active [TagStructValidator].
//
// Supported dst forms:
//   - nil: marker-only presence check (e.g. `@:"CacheSkip"`); errors if arguments or `${path}` are given.
//   - *S: binds a single occurrence into struct pointer *S (errors if `name` appears more than once).
//   - *[]S or *[]*S: binds all repeated occurrences of `name` on the field.
//
// Returns (false, nil) when field is nil, has no `@` tag, or does not contain `name`.
func (this *TypeCache) BindMember(field *reflect.StructField, name string, dst any) (bool, Error) {
	kind, schema, err := this.validateMemberTarget(dst)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(name) == "" {
		return false, NewError("AnnotationTagError", "Annotation name must not be empty")
	}
	if field == nil || (field.Anonymous && field.Type != nil && field.Type.Kind() == reflect.Interface) {
		return false, nil
	}
	atTag, ok := field.Tag.Lookup("@")
	if !ok {
		return false, nil
	}

	parsed, err := ParseAtTagRaw(atTag)
	if err != nil {
		return false, err
	}

	var matches []ParsedAtAnnotation
	for _, anno := range parsed {
		if anno.Name == name {
			matches = append(matches, anno)
		}
	}
	if len(matches) == 0 {
		return false, nil
	}

	switch kind {
	case memberTargetMarkerOnly:
		if len(matches) > 1 {
			return true, NewError("AnnotationTagError", "Duplicate annotation on field", "annotation", name, "field", field.Name)
		}
		if matches[0].ConfigPath != "" || matches[0].HasBraces {
			return true, NewError("AnnotationTagError", "Marker annotation does not accept arguments", "annotation", name, "field", field.Name)
		}
		return true, nil

	case memberTargetStruct:
		if len(matches) > 1 {
			return true, NewError("AnnotationTagError", "Duplicate annotation on field", "annotation", name, "field", field.Name)
		}
		entries, entryErr := ParseAtEntries(matches[0].RawBody)
		if entryErr != nil {
			return true, entryErr
		}
		if err := this.bindToStruct(name, schema, dst, matches[0].ConfigPath, entries); err != nil {
			return true, err
		}
		return true, nil

	default:
		sliceDst := reflect.ValueOf(dst).Elem()
		out := reflect.MakeSlice(sliceDst.Type(), 0, len(matches))
		for _, match := range matches {
			entries, entryErr := ParseAtEntries(match.RawBody)
			if entryErr != nil {
				return true, entryErr
			}
			elemPtr := reflect.New(schema.structType)
			if err := this.bindToStruct(name, schema, elemPtr.Interface(), match.ConfigPath, entries); err != nil {
				return true, err
			}
			if kind == memberTargetSliceOfStructPtrs {
				out = reflect.Append(out, elemPtr)
			} else {
				out = reflect.Append(out, elemPtr.Elem())
			}
		}
		sliceDst.Set(out)
		return true, nil
	}
}
