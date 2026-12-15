package locales_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/pkg/i18n/locales"
)

func TestLocales(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Pkg/I18n/Locales Suite")
}

var _ = Describe("FindLocale", func() {
	It("finds simple and regional locales using native casing", func() {
		for code, expected := range map[string]string{
			"en":         "en",
			"fr":         "fr",
			"fr_FR":      "fr_FR",
			"en_US":      "en_US",
			"hy":         "hy",
			"pt_BR":      "pt_BR",
			"az_Cyrl_AZ": "az_Cyrl_AZ",
			"zh_Hant_TW": "zh_Hant_TW",
		} {
			loc, ok := locales.FindLocale(code)
			Expect(ok).To(BeTrue(), code)
			Expect(loc).NotTo(BeNil(), code)
			Expect(loc.Locale()).To(Equal(expected))
		}
	})

	It("rejects non-native uppercase and unknown locale identifiers", func() {
		for _, invalid := range []string{"", "EN", "FR", "FR_FR", "PT_BR", "unknown"} {
			loc, ok := locales.FindLocale(invalid)
			Expect(ok).To(BeFalse(), invalid)
			Expect(loc).To(BeNil(), invalid)
		}
	})
})

var _ = Describe("FindValidationTranslation", func() {
	It("finds all built-in validation translation functions using native casing", func() {
		codes := []string{
			"ar", "de", "en", "es", "fa", "fr", "hy", "id", "it", "ja", "ko",
			"lv", "nl", "pl", "pt", "pt_BR", "ru", "th", "tr", "uk", "vi", "zh", "zh_tw",
		}
		for _, code := range codes {
			fn, ok := locales.FindValidationTranslation(code)
			Expect(ok).To(BeTrue(), code)
			Expect(fn).NotTo(BeNil(), code)
		}
	})

	It("rejects non-native uppercase and unknown validation translation identifiers", func() {
		for _, invalid := range []string{"", "EN", "FR", "PT_BR", "ZH_TW", "zh_TW", "fr_FR", "unknown"} {
			fn, ok := locales.FindValidationTranslation(invalid)
			Expect(ok).To(BeFalse(), invalid)
			Expect(fn).To(BeNil(), invalid)
		}
	})
})
