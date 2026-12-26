package config

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/locales/en"
	"github.com/go-playground/validator/v10"
	entranslations "github.com/go-playground/validator/v10/translations/en"
)

// ValidationError represents a configuration validation failure with localized field error messages.
type ValidationError struct {
	wrapped error
	*DefaultError
	translations validator.ValidationErrorsTranslations
}

// NewValidationError constructs a ValidationError wrapping err with localized field translations.
func NewValidationError(err error, translations validator.ValidationErrorsTranslations) *ValidationError {
	keys := slices.Sorted(maps.Keys(translations))
	msgs := make([]string, 0, len(keys))
	for _, k := range keys {
		msgs = append(msgs, translations[k])
	}
	return &ValidationError{
		wrapped:      err,
		DefaultError: NewError("ValidationError", strings.Join(msgs, "; ")),
		translations: translations,
	}
}

// Unwrap returns the underlying validation error.
func (this *ValidationError) Unwrap() error {
	return this.wrapped
}

// Translations returns the localized field-level validation error messages.
func (this *ValidationError) Translations() validator.ValidationErrorsTranslations {
	return this.translations
}

// initValidator initializes the default English MessageSourceValidator on this Config,
// configuring tag name resolution to report original unexported field names.
func (this *Config) initValidator() {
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

// getValidator returns this Config's MessageSourceValidator instance, lazily initializing it on a zero-value Config
// while keeping constructed configs and child configs sharing their pre-initialized validator.
func (this *Config) getValidator() i18n.MessageSourceValidator {
	this.validatorLock.Lock()
	defer this.validatorLock.Unlock()
	if this.validator == nil {
		this.initValidator()
	}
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

// ValidateExported validates an exported struct (or pointer to an exported struct) directly
// using the configured MessageSourceValidator and returns a localized ValidationError on failure.
func (this *Config) ValidateExported(obj any) Error {
	if obj != nil {
		if val := reflect.ValueOf(obj); val.Kind() == reflect.Struct {
			ptr := reflect.New(val.Type())
			ptr.Elem().Set(val)
			obj = ptr.Interface()
		}
	}
	v := this.getValidator()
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
func (this *Config) validate(obj any) Error {
	val := reflect.ValueOf(obj)

	// 1. Extract the original struct name
	origType := val.Elem().Type()
	rootName, _, _ := strings.Cut(origType.Name(), "[")
	// Ensure the wrapper field is exported
	rootName = strings.ToUpper(rootName[:1]) + rootName[1:]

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

	// 5. Pass a pointer to our fully-exported anonymous shadow struct to the MessageSourceValidator!
	v := this.getValidator()
	if err := v.Validate(wrapperVal.Addr().Interface()); err != nil {
		if valErrs, ok := errors.AsType[validator.ValidationErrors](err); ok {
			return NewValidationError(err, translateValidationErrors(v, valErrs))
		}
		return NewErrorFrom(err)
	}
	return nil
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
		for f := range t.Fields() {
			exportName := strings.ToUpper(f.Name[:1]) + f.Name[1:]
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
