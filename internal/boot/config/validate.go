package config

import (
	"errors"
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
func (this *configValidator) validate(obj any) Error {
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
func (this *configValidator) proxyType(t reflect.Type) reflect.Type {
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
			tag += `private:"` + f.Name + `"`
			fields = append(fields, reflect.StructField{
				Name: exportName,
				Type: this.proxyType(f.Type),
				Tag:  reflect.StructTag(tag),
			})
		}
		return reflect.StructOf(fields)
	default:
		return t
	}
}

// proxyValue recursively traverses the data, extracts private fields using unsafe,
// and populates the new dynamically generated shadow types.
func (this *configValidator) proxyValue(v reflect.Value) reflect.Value {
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
			addrVal.Elem().Set(v)
			v = addrVal.Elem()
		}

		t := v.Type()
		pt := this.proxyType(t)
		pval := reflect.New(pt).Elem()

		for i := range t.NumField() {
			f := t.Field(i)
			fieldVal := v.Field(i)

			if !f.IsExported() {
				fieldVal = UnprotectValue(fieldVal)
			}

			pval.Field(i).Set(this.proxyValue(fieldVal))
		}
		return pval

	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(this.proxyType(v.Type()))
		}
		pt := this.proxyType(v.Type())
		pval := reflect.MakeSlice(pt, v.Len(), v.Cap())
		for i := range v.Len() {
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
			pval.SetMapIndex(this.proxyValue(iter.Key()), this.proxyValue(iter.Value()))
		}
		return pval

	default:
		return v
	}
}
