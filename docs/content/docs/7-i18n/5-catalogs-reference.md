---
title: "Predefined Catalogs Reference"
weight: 5
---

# Predefined Catalogs Reference

The `github.com/BeamFoundry/rays/pkg/i18n/locales` package eliminates boilerplate by providing pre-instantiated singletons for standard locales and pre-registered validation translation functions.

---

## Predefined Locales

The `Locales` struct contains pre-instantiated [Go-Playground Locales](https://github.com/go-playground/locales) singletons for 764 standard language and territory combinations. Because Go requires exported struct fields to begin with an uppercase letter, the struct constants use uppercase names (`Locales.FR_FR`), while `FindLocale` looks up locales using their native case (`"fr_FR"`).

### Common Locales

```go
import "github.com/BeamFoundry/rays/pkg/i18n/locales"

// English
locales.Locales.EN      // English (base)
locales.Locales.EN_US   // English (United States)
locales.Locales.EN_GB   // English (United Kingdom)
locales.Locales.EN_CA   // English (Canada)
locales.Locales.EN_AU   // English (Australia)

// French
locales.Locales.FR      // French (base)
locales.Locales.FR_FR   // French (France)
locales.Locales.FR_CA   // French (Canada)
locales.Locales.FR_BE   // French (Belgium)
locales.Locales.FR_CH   // French (Switzerland)

// German
locales.Locales.DE      // German (base)
locales.Locales.DE_DE   // German (Germany)
locales.Locales.DE_AT   // German (Austria)
locales.Locales.DE_CH   // German (Switzerland)

// Spanish
locales.Locales.ES      // Spanish (base)
locales.Locales.ES_ES   // Spanish (Spain)
locales.Locales.ES_MX   // Spanish (Mexico)

// Other European Languages
locales.Locales.IT      // Italian
locales.Locales.PT      // Portuguese
locales.Locales.PT_BR   // Portuguese (Brazil)
locales.Locales.NL      // Dutch
locales.Locales.PL      // Polish
locales.Locales.RU      // Russian
locales.Locales.UK      // Ukrainian

// Asian Languages
locales.Locales.JA      // Japanese
locales.Locales.KO      // Korean
locales.Locales.ZH      // Chinese (Simplified)
locales.Locales.ZH_TW   // Chinese (Traditional)
locales.Locales.VI      // Vietnamese
locales.Locales.TH      // Thai
locales.Locales.ID      // Indonesian

// Middle Eastern Languages
locales.Locales.AR      // Arabic
locales.Locales.FA      // Persian / Farsi
locales.Locales.TR      // Turkish
```

### Usage with Message Bundles

Pass any `Locales` singleton to `messageSource.NewMessageBundle()` or `messageSource.FindMessageBundle()`, or resolve one dynamically by its native identifier with `locales.FindLocale()`:

```go
bundle := messageSource.NewMessageBundle(locales.Locales.DE)

if loc, ok := locales.FindLocale("fr_FR"); ok {
    frBundle := messageSource.NewMessageBundle(loc)
    _ = frBundle
}
```

---

## Predefined Validation Translations

The `ValidationTranslations` struct provides ready-to-use registration functions that load built-in translation catalogs for Go-Playground Validator into a `LocaleMessageBundle`.

### Loading Validation Translations

```go
import "github.com/BeamFoundry/rays/pkg/i18n/locales"

// Load English validator translations
if err := bundleEN.LoadValidationTranslation(locales.ValidationTranslations.EN); err != nil {
    return err
}

// Load French validator translations
if err := bundleFR.LoadValidationTranslation(locales.ValidationTranslations.FR); err != nil {
    return err
}
```

### Supported Languages (23 Translations)

Use either the Go struct constants on `locales.ValidationTranslations` or look them up by their native code via `locales.FindValidationTranslation(code)`:

| Native Code | Language | Registration Constant |
| :--- | :--- | :--- |
| `ar` | Arabic | `locales.ValidationTranslations.AR` |
| `de` | German | `locales.ValidationTranslations.DE` |
| `en` | English | `locales.ValidationTranslations.EN` |
| `es` | Spanish | `locales.ValidationTranslations.ES` |
| `fa` | Persian (Farsi) | `locales.ValidationTranslations.FA` |
| `fr` | French | `locales.ValidationTranslations.FR` |
| `hy` | Armenian | `locales.ValidationTranslations.HY` |
| `id` | Indonesian | `locales.ValidationTranslations.ID` |
| `it` | Italian | `locales.ValidationTranslations.IT` |
| `ja` | Japanese | `locales.ValidationTranslations.JA` |
| `ko` | Korean | `locales.ValidationTranslations.KO` |
| `lv` | Latvian | `locales.ValidationTranslations.LV` |
| `nl` | Dutch | `locales.ValidationTranslations.NL` |
| `pl` | Polish | `locales.ValidationTranslations.PL` |
| `pt` | Portuguese | `locales.ValidationTranslations.PT` |
| `pt_BR` | Portuguese (Brazil) | `locales.ValidationTranslations.PT_BR` |
| `ru` | Russian | `locales.ValidationTranslations.RU` |
| `th` | Thai | `locales.ValidationTranslations.TH` |
| `tr` | Turkish | `locales.ValidationTranslations.TR` |
| `uk` | Ukrainian | `locales.ValidationTranslations.UK` |
| `vi` | Vietnamese | `locales.ValidationTranslations.VI` |
| `zh` | Chinese (Simplified) | `locales.ValidationTranslations.ZH` |
| `zh_tw` | Chinese (Traditional) | `locales.ValidationTranslations.ZH_TW` |
