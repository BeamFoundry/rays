---
title: "Container Configuration"
weight: 2
---

# Container Configuration

Rays provides two complementary layers of internationalization:

1. **Built-In Rays Bootstrap Localization (`rays.locale` & `rays.localization`)**: Initialized automatically during bootstrap with a `DefaultLocaleContextHolder`, `MessageSource`, and `MessageSourceValidator` used to validate `ConfigurationProperties` and supply framework translations. It is kept isolated from your container Beams so it never conflicts with your application's own i18n setup.
2. **Application-Level IoC Configuration**: Your own `Configuration` Beam publishing request-scoped (`ThreadLocaleContextHolder`) or custom `MessageSource` / `MessageSourceValidator` Beams for HTTP handlers and business logic.

---

## Built-In Rays Bootstrap Localization

During bootstrap, Rays loads an embedded default `localization.yaml` configuration that sets `rays.locale` to `en` and registers all 23 built-in locale/validator translation pairs under `rays.localization.bundles`:

```yaml
rays:
  locale: en
  localization:
    bundles:
      ar: ar
      de: de
      en: en
      es: es
      fa: fa
      fr: fr
      hy: hy
      id: id
      it: it
      ja: ja
      ko: ko
      lv: lv
      nl: nl
      pl: pl
      pt: pt
      pt_BR: pt_BR
      ru: ru
      th: th
      tr: tr
      uk: uk
      vi: vi
      zh: zh
      zh_Hant_TW: zh_tw
```

### Native-Case Identifiers

Both locale identifiers (`rays.locale`, keys of `rays.localization.bundles`, and keys of `rays.localization.messages`) and validator translation identifiers (values of `rays.localization.bundles`) use their **native case** rather than the uppercase Go struct field names in `pkg/i18n/locales`:

- Locales: `en`, `fr`, `fr_FR`, `en_US`, `pt_BR`, `zh_Hant_TW`, `az_Cyrl_AZ`, ...
- Validator translations: `ar`, `de`, `en`, `es`, `fa`, `fr`, `hy`, `id`, `it`, `ja`, `ko`, `lv`, `nl`, `pl`, `pt`, `pt_BR`, `ru`, `th`, `tr`, `uk`, `vi`, `zh`, `zh_tw`

Non-native casing (such as `FR_FR` or `ZH_TW`) or unknown identifiers are rejected during configuration unmarshaling.

### Customizing Rays Localization in `application.yaml`

You can change the active Rays locale, add regional bundles mapped to a built-in validator translation pack, and optionally define framework message catalogs under `rays.localization.messages` (using the same `LocalizedMessages` structure as application catalogs):

```yaml
rays:
  locale: fr_FR
  localization:
    bundles:
      fr_FR: fr
    messages:
      fr_FR:
        translation:
          fields.kafkaconfig.brokers: "Serveurs Kafka"
```

You can also override the active locale at launch time via CLI flags or environment variables (for example, `--override rays.locale=fr` or `RAYS_LOCALE=fr`).

---

## Application-Level IoC Configuration

To expose internationalization to your own web handlers, templates, and services, declare an application `Configuration` Beam.

### 1. Defining Configuration Properties

First, define a struct embedding `ConfigurationProperties` to bind the `localization` section from your `application.yaml` file:

```go
package config

import (
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/i18n"
)

// LocalizationProperties binds messages from application.yaml under "localization".
type LocalizationProperties struct {
    ConfigurationProperties `Name:"localization"`
    messages                map[string]LocalizedMessages
}
```

Rays automatically maps the YAML properties to the internal `LocalizedMessages` struct containing `translation`, `cardinal`, `ordinal`, and `ranges` maps.

---

### 2. The Localization Configuration Beam

Next, define your `LocalizationConfig` struct embedding `Configuration`. During the container's `PostConstruct()` lifecycle hook, it initializes the `ThreadLocaleContextHolder`, creates the central `DefaultMessageSource`, and registers each supported locale:

```go
package config

import (
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/i18n"
    . "github.com/BeamFoundry/rays/pkg/i18n/locales"
    . "github.com/BeamFoundry/rays/pkg/lang"
    . "github.com/BeamFoundry/rays/pkg/web"
)

// LocalizationConfig configures and publishes all i18n Beams.
type LocalizationConfig struct {
    Configuration
    localizations       *LocalizationProperties `@:"Inject"`
    localeContextHolder *ThreadLocaleContextHolder
    messageSource       *DefaultMessageSource
}

// Compile-time check ensuring Stereotype compliance
var _, _ = any(&LocalizationConfig{}).(Stereotype)

// PostConstruct initializes message bundles and validators after injection.
func (this *LocalizationConfig) PostConstruct() Error {
    defaultLocale := Locales.EN

    // 1. Initialize thread-scoped locale holder and central message source
    this.localeContextHolder = ThreadLocaleContextHolder{}.New(defaultLocale)
    this.messageSource = DefaultMessageSource{}.New(defaultLocale)

    // 2. Configure default bundle (English)
    bundleEN := this.messageSource.DefaultMessageBundle()
    if err := bundleEN.LoadValidationTranslation(ValidationTranslations.EN); err != nil {
        return NewErrorFrom(err)
    }
    if this.localizations != nil && this.localizations.messages != nil {
        if err := bundleEN.LoadLocalizedMessages(this.localizations.messages["en"]); err != nil {
            return NewErrorFrom(err)
        }
    }

    // 3. Configure additional bundle (French)
    bundleFR := this.messageSource.NewMessageBundle(Locales.FR)
    if err := bundleFR.LoadValidationTranslation(ValidationTranslations.FR); err != nil {
        return NewErrorFrom(err)
    }
    if this.localizations != nil && this.localizations.messages != nil {
        if err := bundleFR.LoadLocalizedMessages(this.localizations.messages["fr"]); err != nil {
            return NewErrorFrom(err)
        }
    }

    return nil
}

// LocaleContextHolder exposes the request-scoped locale holder.
func (this *LocalizationConfig) LocaleContextHolder() LocaleContextHolder {
    return this.localeContextHolder
}

// MessageSource exposes the central message source registry.
func (this *LocalizationConfig) MessageSource() MessageSource {
    return this.messageSource
}

// MessageSourceValidator exposes the struct validation engine.
func (this *LocalizationConfig) MessageSourceValidator() MessageSourceValidator {
    return DefaultMessageSourceValidator{}.New(this.localeContextHolder, this.messageSource)
}

// LocaleFuncMap exposes the template function map for html/template.
func (this *LocalizationConfig) LocaleFuncMap() *LocaleFuncMap {
    return LocaleFuncMap{}.New(this.localeContextHolder, this.messageSource)
}
```

---

### 3. Published Beams & Their Purposes

By exposing factory methods on `LocalizationConfig`, the container makes the following Beams available for injection:

| Beam Type | Interface | Typical Use Case |
| :--- | :--- | :--- |
| `LocaleContextHolder` | Interface | HTTP middlewares to set the active locale per request; services needing to query the active locale. |
| `MessageSource` | Interface | Services needing direct programmatic access to locale message bundles. |
| `MessageSourceValidator` | Interface | API controllers and form handlers validating incoming requests and translating error messages. |
| `*LocaleFuncMap` | Pointer to struct | Template rendering pipelines needing i18n functions (`translate`, `cardinal`, etc.). |

---

### 4. Injecting into Application Services

Once configured, any application service can inject the i18n Beams using standard Rays `@:"Inject"` tags:

```go
package services

import (
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/i18n"
    . "github.com/BeamFoundry/rays/pkg/lang"
)

type NotificationService struct {
    Service
    messageSource MessageSource       `@:"Inject"`
    contextHolder LocaleContextHolder `@:"Inject"`
    logger        Logging             `@:"Inject"`
}

func (s *NotificationService) SendWelcomeEmail(userName, email string) Error {
    // Look up the bundle matching the current user's request locale
    currentLocale := s.contextHolder.Get()
    bundle := s.messageSource.FindMessageBundle(currentLocale)

    welcomeText, err := bundle.Translate("welcome_user", userName)
    if err != nil {
        return NewErrorFrom(err)
    }

    s.logger.Info("Sending localized email", "to", email, "subject", welcomeText)
    return nil
}
```
