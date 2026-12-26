package boot

import (
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/BeamFoundry/rays/internal/services"
	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	"github.com/BeamFoundry/rays/pkg/i18n/locales"
	. "github.com/BeamFoundry/rays/pkg/lang"
	ut "github.com/go-playground/universal-translator"
)

// loadValidationTranslation delegates validation translation registration onto a bundle.
// Declared as a package variable to allow deterministic failure-path testing.
var loadValidationTranslation = func(bundle i18n.LocaleMessageBundle, fn i18n.ValidationTranslationFunction) error {
	return bundle.LoadValidationTranslation(fn)
}

// loadLocalizedMessages delegates localized message registration onto a bundle.
// Declared as a package variable to allow deterministic failure-path testing.
var loadLocalizedMessages = func(bundle i18n.LocaleMessageBundle, msgs i18n.LocalizedMessages) error {
	return bundle.LoadLocalizedMessages(msgs)
}

// Locale represents a configurable native-case locale identifier (for example,
// "en", "fr", "fr_FR", "pt_BR", or "zh_Hant_TW") validated against [locales.FindLocale].
type Locale string

// Locale returns the underlying [i18n.Locale] for this identifier, or nil if unset or unknown.
func (this Locale) Locale() i18n.Locale {
	loc, _ := locales.FindLocale(string(this))
	return loc
}

// String returns the native locale identifier string.
func (this Locale) String() string {
	return string(this)
}

// MarshalText implements [encoding.TextMarshaler], encoding the native locale identifier.
func (this Locale) MarshalText() ([]byte, error) {
	return []byte(this), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], validating that text matches a
// known native locale identifier in [locales.FindLocale].
func (this *Locale) UnmarshalText(text []byte) error {
	code := string(text)
	if _, ok := locales.FindLocale(code); !ok {
		return NewError("IllegalArgumentError", "Invalid Locale value", "locale", code)
	}
	*this = Locale(code)
	return nil
}

// ValidationTranslationFunction represents a configurable native-case validator
// translation identifier (for example, "en", "fr", "hy", "pt_BR", or "zh_tw")
// validated against [locales.FindValidationTranslation].
type ValidationTranslationFunction string

// Func returns the underlying [i18n.ValidationTranslationFunction] for this identifier,
// or nil if unset or unknown.
func (this ValidationTranslationFunction) Func() i18n.ValidationTranslationFunction {
	fn, _ := locales.FindValidationTranslation(string(this))
	return fn
}

// String returns the native validation translation identifier string.
func (this ValidationTranslationFunction) String() string {
	return string(this)
}

// MarshalText implements [encoding.TextMarshaler], encoding the native validation translation identifier.
func (this ValidationTranslationFunction) MarshalText() ([]byte, error) {
	return []byte(this), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], validating that text matches a
// known native validation translation identifier in [locales.FindValidationTranslation].
func (this *ValidationTranslationFunction) UnmarshalText(text []byte) error {
	code := string(text)
	if _, ok := locales.FindValidationTranslation(code); !ok {
		return NewError("IllegalArgumentError", "Invalid ValidationTranslationFunction value", "translation", code)
	}
	*this = ValidationTranslationFunction(code)
	return nil
}

// raysLocaleProperties binds the top-level "rays.locale" configuration key.
type raysLocaleProperties struct {
	locale Locale
}

// LocalizationProperties holds configuration properties under the "rays.localization" namespace.
type LocalizationProperties struct {
	ConfigurationProperties `Name:"rays.localization"`
	bundles                 map[Locale]ValidationTranslationFunction
	messages                map[string]i18n.LocalizedMessages
}

var _, _ = any(&LocalizationProperties{}).(Stereotype)

// Bundles returns the configured mapping of native locales to their validator translation functions.
func (this *LocalizationProperties) Bundles() map[Locale]ValidationTranslationFunction {
	return this.bundles
}

// Messages returns the configured localized message catalogs keyed by native locale identifier.
func (this *LocalizationProperties) Messages() map[string]i18n.LocalizedMessages {
	return this.messages
}

// raysLocalizer adapts a Rays-scoped [i18n.LocaleContextHolder] and [i18n.MessageSource]
// to the cycle-free [services.Localizer] interface.
type raysLocalizer struct {
	holder i18n.LocaleContextHolder
	source i18n.MessageSource
}

var _ services.Localizer = &raysLocalizer{}

// bundle resolves the active [i18n.LocaleMessageBundle] from the current locale context.
func (this *raysLocalizer) bundle() i18n.LocaleMessageBundle {
	return this.source.FindMessageBundle(this.holder.Get())
}

// Locale implements [services.Localizer.Locale].
func (this *raysLocalizer) Locale() string {
	return this.holder.Get().Locale()
}

// normalizeTranslationResult maps universal-translator's missing-key sentinel to
// [services.ErrTranslationNotFound] while preserving valid results and other errors.
func normalizeTranslationResult(res string, err error) (string, error) {
	if errors.Is(err, ut.ErrUnknownTranslation) {
		return "", services.ErrTranslationNotFound
	}
	return res, err
}

// Translate implements [services.Localizer.Translate].
func (this *raysLocalizer) Translate(key string, params ...string) (string, error) {
	return normalizeTranslationResult(this.bundle().Translate(key, params...))
}

// Cardinal implements [services.Localizer.Cardinal].
func (this *raysLocalizer) Cardinal(key string, num float64) (string, error) {
	return normalizeTranslationResult(this.bundle().Cardinal(key, num))
}

// CardinalWithPrecision implements [services.Localizer.CardinalWithPrecision].
func (this *raysLocalizer) CardinalWithPrecision(key string, num float64, precision uint64) (string, error) {
	return normalizeTranslationResult(this.bundle().CardinalWithPrecision(key, num, precision))
}

// Ordinal implements [services.Localizer.Ordinal].
func (this *raysLocalizer) Ordinal(key string, num float64) (string, error) {
	return normalizeTranslationResult(this.bundle().Ordinal(key, num))
}

// OrdinalWithPrecision implements [services.Localizer.OrdinalWithPrecision].
func (this *raysLocalizer) OrdinalWithPrecision(key string, num float64, precision uint64) (string, error) {
	return normalizeTranslationResult(this.bundle().OrdinalWithPrecision(key, num, precision))
}

// Range implements [services.Localizer.Range].
func (this *raysLocalizer) Range(key string, num1, num2 float64) (string, error) {
	return normalizeTranslationResult(this.bundle().Range(key, num1, num2))
}

// RangeWithPrecision implements [services.Localizer.RangeWithPrecision].
func (this *raysLocalizer) RangeWithPrecision(key string, num1, num2 float64, precision uint64) (string, error) {
	return normalizeTranslationResult(this.bundle().RangeWithPrecision(key, num1, num2, precision))
}

// configureMessageSourceValidator registers a tag name lookup function on ms's underlying
// go-playground validator that prioritizes `config` and `private` tags, then standard
// serialization tags (`json`, `form`, `xml`, `field`), falling back to acronym-aware
// lowerCamelCase so exported config binding and proxied ConfigurationProperties stay consistent.
func configureMessageSourceValidator(ms i18n.MessageSource) {
	ms.Validator().RegisterTagNameFunc(func(field reflect.StructField) string {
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
}

// localizationBundle groups the Rays-scoped localization objects initialized during bootstrap.
type localizationBundle struct {
	holder    i18n.LocaleContextHolder
	source    i18n.MessageSource
	validator i18n.MessageSourceValidator
	localizer services.Localizer
}

// newDefaultLocalization constructs the default English Rays-scoped localization bundle
// used prior to Boot() and after Reset().
func newDefaultLocalization() localizationBundle {
	defaultLocale := locales.Locales.EN
	holder := i18n.DefaultLocaleContextHolder{}.New(defaultLocale)
	ms := i18n.DefaultMessageSource{}.New(defaultLocale)
	configureMessageSourceValidator(ms)
	//nolint:errcheck // Built-in English validator translations cannot fail on a valid translator
	_ = ms.DefaultMessageBundle().LoadValidationTranslation(locales.ValidationTranslations.EN)
	return localizationBundle{
		holder:    holder,
		source:    ms,
		validator: i18n.DefaultMessageSourceValidator{}.New(holder, ms),
		localizer: &raysLocalizer{holder: holder, source: ms},
	}
}

// buildLocalization constructs a configured Rays-scoped localization bundle from the
// optional default locale ("rays.locale") and "rays.localization" properties.
func buildLocalization(defaultLocale Locale, props *LocalizationProperties) (localizationBundle, Error) {
	activeLocale := locales.Locales.EN
	if defaultLocale != "" {
		loc := defaultLocale.Locale()
		if loc == nil {
			return localizationBundle{}, NewError("IllegalArgumentError", "Invalid Locale value", "locale", defaultLocale.String())
		}
		activeLocale = loc
	}

	sourceDefault := locales.Locales.EN
	if props != nil {
		activeKey := Locale(activeLocale.Locale())
		_, inBundles := props.bundles[activeKey]
		_, inMessages := props.messages[activeLocale.Locale()]
		if inBundles || inMessages {
			sourceDefault = activeLocale
		}
	}

	holder := i18n.DefaultLocaleContextHolder{}.New(activeLocale)
	ms := i18n.DefaultMessageSource{}.New(sourceDefault)
	configureMessageSourceValidator(ms)

	if props != nil {
		for _, locKey := range slices.Sorted(maps.Keys(props.bundles)) {
			loc := locKey.Locale()
			if loc == nil {
				return localizationBundle{}, NewError("IllegalArgumentError", "Invalid locale in rays.localization.bundles", "locale", locKey.String())
			}
			fnKey := props.bundles[locKey]
			fn := fnKey.Func()
			if fn == nil {
				return localizationBundle{}, NewError("IllegalArgumentError", "Invalid validation translation in rays.localization.bundles", "locale", locKey.String(), "translation", fnKey.String())
			}
			bundle := ms.NewMessageBundle(loc)
			if err := loadValidationTranslation(bundle, fn); err != nil {
				return localizationBundle{}, NewErrorFrom(err)
			}
		}

		for _, locName := range slices.Sorted(maps.Keys(props.messages)) {
			loc, ok := locales.FindLocale(locName)
			if !ok {
				return localizationBundle{}, NewError("IllegalArgumentError", "Invalid locale in rays.localization.messages", "locale", locName)
			}
			msgs := props.messages[locName]
			verifySource := i18n.DefaultMessageSource{}.New(loc)
			if err := verifySource.DefaultMessageBundle().LoadLocalizedMessages(msgs); err != nil {
				return localizationBundle{}, NewErrorFrom(err)
			}
			if err := verifySource.UniversalTranslator().VerifyTranslations(); err != nil {
				return localizationBundle{}, NewErrorFrom(err)
			}
			bundle := ms.NewMessageBundle(loc)
			if err := loadLocalizedMessages(bundle, msgs); err != nil {
				return localizationBundle{}, NewErrorFrom(err)
			}
		}
	}

	// Under normal BootLoader execution the embedded localization.yaml always provides "en"
	// (and config maps merge rather than replace), so "en" should never be absent; checking it
	// directly is a zero-cost safeguard when buildLocalization is called in isolation.
	if (props == nil || props.bundles[Locale(locales.Locales.EN.Locale())] == "") && sourceDefault == locales.Locales.EN {
		//nolint:errcheck // Built-in English validator translations cannot fail on a valid translator
		_ = ms.DefaultMessageBundle().LoadValidationTranslation(locales.ValidationTranslations.EN)
	}

	return localizationBundle{
		holder:    holder,
		source:    ms,
		validator: i18n.DefaultMessageSourceValidator{}.New(holder, ms),
		localizer: &raysLocalizer{holder: holder, source: ms},
	}, nil
}
