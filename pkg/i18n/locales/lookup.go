package locales

import (
	"reflect"

	. "github.com/BeamFoundry/rays/pkg/i18n"
)

var (
	localesByName                map[string]Locale
	validationTranslationsByName = map[string]ValidationTranslationFunction{
		"ar":    ValidationTranslations.AR,
		"de":    ValidationTranslations.DE,
		"en":    ValidationTranslations.EN,
		"es":    ValidationTranslations.ES,
		"fa":    ValidationTranslations.FA,
		"fr":    ValidationTranslations.FR,
		"hy":    ValidationTranslations.HY,
		"id":    ValidationTranslations.ID,
		"it":    ValidationTranslations.IT,
		"ja":    ValidationTranslations.JA,
		"ko":    ValidationTranslations.KO,
		"lv":    ValidationTranslations.LV,
		"nl":    ValidationTranslations.NL,
		"pl":    ValidationTranslations.PL,
		"pt":    ValidationTranslations.PT,
		"pt_BR": ValidationTranslations.PT_BR,
		"ru":    ValidationTranslations.RU,
		"th":    ValidationTranslations.TH,
		"tr":    ValidationTranslations.TR,
		"uk":    ValidationTranslations.UK,
		"vi":    ValidationTranslations.VI,
		"zh":    ValidationTranslations.ZH,
		"zh_tw": ValidationTranslations.ZH_TW,
	}
)

func init() {
	v := reflect.ValueOf(Locales)
	localesByName = make(map[string]Locale, v.NumField())
	for _, field := range v.Fields() {
		loc := field.Interface().(Locale)
		localesByName[loc.Locale()] = loc
	}
}

// FindLocale looks up a predefined [Locale] by its native go-playground/locales
// identifier (for example, "en", "fr", "fr_FR", "pt_BR", or "zh_Hant_TW").
// It returns the matching Locale and true if found, or nil and false otherwise.
func FindLocale(name string) (Locale, bool) {
	loc, ok := localesByName[name]
	return loc, ok
}

// FindValidationTranslation looks up a predefined [ValidationTranslationFunction]
// by its native go-playground/validator translation package identifier
// (for example, "en", "fr", "hy", "pt_BR", or "zh_tw").
// It returns the matching function and true if found, or nil and false otherwise.
func FindValidationTranslation(name string) (ValidationTranslationFunction, bool) {
	fn, ok := validationTranslationsByName[name]
	return fn, ok
}
