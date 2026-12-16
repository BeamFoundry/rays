package boot

import (
	"github.com/BeamFoundry/rays/pkg/i18n"
)

// SetLoadValidationTranslation overrides the validation translation registration seam
// for testing and returns a restore function.
func SetLoadValidationTranslation(fn func(i18n.LocaleMessageBundle, i18n.ValidationTranslationFunction) error) func() {
	prev := loadValidationTranslation
	loadValidationTranslation = fn
	return func() {
		loadValidationTranslation = prev
	}
}

// SetLoadLocalizedMessages overrides the localized message registration seam
// for testing and returns a restore function.
func SetLoadLocalizedMessages(fn func(i18n.LocaleMessageBundle, i18n.LocalizedMessages) error) func() {
	prev := loadLocalizedMessages
	loadLocalizedMessages = fn
	return func() {
		loadLocalizedMessages = prev
	}
}

// TestLocalizationBundle exposes the Rays-scoped localization objects returned by [BuildLocalizationForTest].
type TestLocalizationBundle struct {
	Holder    i18n.LocaleContextHolder
	Source    i18n.MessageSource
	Validator i18n.MessageSourceValidator
}

// NewLocalizationPropertiesForTest constructs a LocalizationProperties instance with explicit
// bundles for unit tests covering defensive buildLocalization guards.
func NewLocalizationPropertiesForTest(bundles map[Locale]ValidationTranslationFunction) *LocalizationProperties {
	return &LocalizationProperties{bundles: bundles}
}

// BuildLocalizationForTest exposes buildLocalization for unit tests covering empty/nil property fallbacks.
func BuildLocalizationForTest(defaultLocale Locale, props *LocalizationProperties) (TestLocalizationBundle, error) {
	b, err := buildLocalization(defaultLocale, props)
	return TestLocalizationBundle{
		Holder:    b.holder,
		Source:    b.source,
		Validator: b.validator,
	}, err
}
