---
title: "Configuration & Profiles"
weight: 4
---

# Configuration & Profiles

In enterprise applications, configuration and environment management go hand-in-hand.

Rays provides a unified system to bind YAML configurations directly to your structs,
override them based on active profiles (e.g., `dev`, `prod`), and conditionally load
specific components depending on the environment.

## 1. Binding Data

Embed `ConfigurationProperties` and define the YAML path via the `Name` tag.

**NOTE:** *Rays strictly enforces a 1-to-1 parity between your
YAML files and your Go code. The `yaml` tag is **not honored**. Only properties with
the exact same case name as the Go struct field will be injected.*

### Valid types

All numeric types, `bool` and `string` are honored.

Rays includes native support for `time.Duration`.
Text values like `"5000ms"` in the YAML file are automatically parsed using Go's standard `time.ParseDuration` function.

Struct and struct pointers (sub-object mapping) are supported.

Struct implementing the `encoding.TextUnmarshaler` interface can also be used (string to struct mapping).
The struct type (not a pointer to that) can be used directly.

Slices of all the above types are supported.

Finally map of `string` and of `encoding.TextUnmarshaler` to all the above types and to other map of those two types are supported.

### Validation

Validation is done using Rays' built-in `MessageSourceValidator` backed by [Go-Playground Validator](https://github.com/go-playground/validator) and the `rays.locale` / `rays.localization` bootstrap configuration, given you provide the corresponding `validate:"..."` tags.

Validation failures return a `ValidationError` whose message is localized according to `rays.locale` (defaulting to `en`), using the validator translation bundles configured under `rays.localization.bundles` and any optional field labels under `rays.localization.messages`. See [Internationalization Container Configuration](../../7-i18n/2-configuration/) and [Localized Struct Validation](../../7-i18n/4-validation/) for details.

NOTE: To validate private fields on a struct, reflection structs will be constructed internally with public fields instead.
If using Cross-Field validation, fields should be indicated in their public form. Errors will be formatted using the original private field instead.

### Example

```go
// myrepo/myapp/services/kafka.go
package services

import (
    "time"
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/lang"
)

// 1. Define the Configuration
type KafkaConfig struct {
    ConfigurationProperties `Name:"app.kafka"`

    // Exact same-case matching is required.
    //
    // Ensure it's not empty and has valid hostname/port string values.
    brokers []string `validate:"gt=0,dive,hostname_port"`

    // Automatically parses a duration string
    // Ensure a minimum value
    timeout time.Duration `validate:"gt=100ms"`
    retry   bool
}

// 2. Inject it into a Service
type KafkaServer struct {
    Service
    config *KafkaConfig `@:"Inject"`
    logger Logging      `@:"Inject"`
}

// 3. Initialize the service using the injected configuration
func (s *KafkaServer) PostConstruct() Error {
    s.logger.Info("Connecting to kafka", "brokers", len(s.config.brokers), "timeout", s.config.timeout)
    return nil
}
```
## 2. Profile-Based Loading

Rays natively supports Spring-like environment profiles. You define a base configuration file, and then create environment-specific overrides using a suffix convention (`-<profile>.yaml`).

When the application boots, the base file is always loaded. If a specific profile is activated, its corresponding file is loaded *on top*, overriding the base values.

### The YAML Files

Place your configuration files in a directory (e.g., `config/`).

```yaml
# config/application.yaml (Loaded for everyone)
rays:
  profiles:
    # Optional comma-separated list of active profiles (used when SetActiveProfiles is empty)
    active: "dev,local"

app:
  kafka:
    brokers: ["localhost:9092"]
    timeout: "5000ms"
    retry: true
```

```yaml
# config/application-prod.yaml (Loaded ONLY if the "prod" profile is active)
app:
  kafka:
    brokers: ["prod-kafka-1:9092", "prod-kafka-2:9092"]
    timeout: "2000ms"
```

### Activating Profiles (`rays.profiles.active`)

Profiles can be activated in three ways, evaluated in the following precedence order (highest to lowest):

1. **Programmatically via `SetActiveProfiles`**: Passing a non-empty slice to `ctx.SetActiveProfiles([]string{"prod"})` before `ctx.Initialize()` always takes precedence. Passing an empty slice (`[]string{}`) falls back to `rays.profiles.active`.
2. **Configuration override**: `ctx.AddOverride("rays.profiles.active", "prod,eu")` (for example from CLI `--override` flags or an environment variable such as `RAYS_PROFILES_ACTIVE`) overrides any value in YAML and works even if `rays.profiles.active` is not declared in `application.yaml`. Setting an override to `""` clears the active profiles from YAML.
3. **Base application configuration (`rays.profiles.active`)**: A comma-separated string in base application YAML files (`<name>.yaml` loaded via `AddConfigFS`, or `LoadConfig` / `LoadConfigAt`). Whitespace around commas is trimmed and duplicate or empty entries are ignored.

Because `rays.profiles.active` is resolved during configuration initialization before profile files are merged, profile-specific overrides for bootstrap settings such as `rays.logging` and `rays.scheduler` take effect automatically.

**NOTE:** *`rays.profiles.active` is only honored in base application configuration (and overrides). It is stripped and ignored when present in default configurations (`AddDefaultConfigFS`, `LoadDefaultConfig`, `LoadDefaultConfigAt`) or in profile-specific configurations (`<name>-<profile>.yaml`, `LoadConfigForProfile`, `LoadConfigForProfileAt`). Additionally, `AddDefaultConfigFS` only loads base files without a `-<profile>` suffix.*


## 3. Conditional Registration

Beyond just overriding values, profiles can completely alter the architecture of your application.

You can use anonymous struct parameters in your `Configuration` factories to conditionally load different Beams based on active profiles or YAML properties.

`ConditionalOnProfile` accepts a comma-separated list of profile expressions via the `Name`, `Profile`, or `Profiles` struct tag. Prefix a profile name with `!` to negate it (matches when that profile is **not** active). Multiple entries are combined with **OR** semantics: for example, ``ConditionalOnProfile `Name:"p1,!p2"` `` activates the Beam if `p1` is active **or** if `p2` is not active.

Both `ConditionalOnProfile` and `ConditionalOnProperty` support `${path}` and `${path:default}` configuration placeholder interpolation in their tag values (for example, ``ConditionalOnProfile `Name:"${app.feature.profiles:dev}"` `` or ``ConditionalOnProperty `Name:"app.cache.driver" HavingValue:"${app.cache.expected:redis}"` ``):
- An explicitly declared `ConditionalOnProfile` expression that resolves to blank/whitespace evaluates to `false` (bare `ConditionalOnProfile` with no profile tag remains `true`).
- An explicitly declared `ConditionalOnProperty` `Name` that resolves to blank/whitespace falls back to `MatchIfMissing` (`false` by default), and an explicitly declared `HavingValue` resolving to `""` checks equality against `""` rather than falling through to boolean parsing.

See [Declarative Annotations & Tag Binding](../6-declarative-annotations/) for full details on `${...}` placeholder interpolation, direct config object binding, and binding custom annotations into structs.

```go
// myrepo/myapp/services/cache.go
package services

import (
    . "github.com/BeamFoundry/rays/pkg/core"

    // Cache implementation
    "repo/cache"
)

// Example of a Cache configuration defined by Conditional
// It is meant to be injected into a not documented Beam.
type CacheConfig struct {
    Configuration
}

// Only loads if the "local" profile is active OR the "prod" profile is NOT active,
// and Redis is not enabled
func (c *CacheConfig) LocalMemoryCache(
    _ struct {
        ConditionalOnProfile  `Name:"local,!prod"`
        ConditionalOnProperty `Name:"redis.enabled" HavingValue:"false" MatchIfMissing:"true"`
    },
) *cache.Cache {
    return &cache.Cache{Kind: "in-memory"}
}

// Only loads if the YAML file contains "redis.enabled: true"
func (c *CacheConfig) RedisCache(
    _ struct {
        ConditionalOnProperty `Name:"redis.enabled" MatchIfMissing:"false"`
    },
) *cache.Cache {
    return &cache.Cache{Kind: "redis"}
}

// Only loads if NO OTHER *Cache beam has been registered yet
func (c *CacheConfig) FallbackCache(
    _ struct {
        ConditionalOnMissingBeam
    },
) *cache.Cache {
    return &cache.Cache{Kind: "noop"}
}
```

### Grouping Conditions (`ConditionalOnAll` and `ConditionalOnAny`)

By default, embedding multiple `BeamConditional` markers directly on a Beam struct (or a `Configuration` factory method's anonymous struct parameter) combines them with logical **AND** — every condition must match for the Beam to be registered.

When you need **OR** semantics, repeated conditions of the same type, or nested boolean expressions, use the generic group markers `ConditionalOnAll[T]` (logical **AND**) and `ConditionalOnAny[T]` (logical **OR**), passing an anonymous struct type `T` whose fields declare the member conditions:

- **`ConditionalOnAll[T]`**: matches only when **all** conditions declared in `T` evaluate to `true`.
- **`ConditionalOnAny[T]`**: matches when **at least one** condition declared in `T` evaluates to `true`.

Both markers work on any `Stereotype` struct (`Component`, `Service`, `Configuration`, etc.) as well as inside `Configuration` factory method anonymous parameter structs (preserving `Configuration` parent-to-child inheritance when a method has no anonymous parameter struct).

#### Repeating Conditions and Combining with Top-Level Conditionals

Because Go does not allow embedding the same interface type anonymously twice in a struct, fields inside `T` may be embedded anonymously **or** declared with a blank (`_`) or custom field name. You can also combine one or more groups (using blank `_` fields if you need multiple groups of the same kind) with direct top-level `BeamConditional` markers — all top-level groups and direct conditions are combined with logical **AND**:

```go
// Loads when the "dev" profile is active AND either "app.cache.local" OR "app.cache.mock" is enabled.
type DevCacheService struct {
    Service
    ConditionalOnProfile `Name:"dev"`
    ConditionalOnAny[struct {
        _ ConditionalOnProperty `Name:"app.cache.local"`
        _ ConditionalOnProperty `Name:"app.cache.mock"`
    }]
}
```

#### Nested Boolean Expressions

`ConditionalOnAll` and `ConditionalOnAny` can be nested arbitrarily to express compound conditions such as `(A OR B) AND (C OR D)`:

```go
// Loads when (app.feature.v1 OR app.feature.v2) AND (profile "eu" OR app.region.override)
type RegionalFeatureService struct {
    Service
    ConditionalOnAll[struct {
        _ ConditionalOnAny[struct {
            _ ConditionalOnProperty `Name:"app.feature.v1"`
            _ ConditionalOnProperty `Name:"app.feature.v2"`
        }]
        _ ConditionalOnAny[struct {
            ConditionalOnProfile  `Name:"eu"`
            ConditionalOnProperty `Name:"app.region.override"`
        }]
    }]
}
```

#### Using `ConditionalOnMissingBeam` Inside Groups

When a Beam combines ordinary conditions with a `PostEventFilter` condition (such as `ConditionalOnMissingBeam`) directly or inside `ConditionalOnAll` / `ConditionalOnAny`, Rays evaluates the ordinary conditions in pass 1 using three-valued logic (`true`, `false`, or `undecided` for `PostEventFilter` leaves). Any Beam whose condition tree is already definitely `false` in pass 1 is rejected immediately so it cannot disqualify other fallbacks; only Beams that remain undecided (or match) proceed to pass 2 where `ConditionalOnMissingBeam` runs against the surviving Beams:

```go
// Registers a fallback cache if no other *cache.Cache survived pass 1,
// OR unconditionally when the "force-fallback" profile is active.
func (c *CacheConfig) FallbackOrForcedCache(
    _ struct {
        ConditionalOnAny[struct {
            ConditionalOnProfile `Name:"force-fallback"`
            ConditionalOnMissingBeam
        }]
    },
) *cache.Cache {
    return &cache.Cache{Kind: "noop"}
}
```

#### Validation, Empty Groups, and Custom Evaluators

- **Upfront tag validation**: All struct tags on both direct and grouped conditions are validated before evaluation starts, so short-circuiting in `ConditionalOnAll` or `ConditionalOnAny` never hides malformed struct tags.
- **Strict group schema & evaluator resolution**: Group fields themselves do not accept struct tags (`AnnotationTagError`), `T` must be a non-cyclic struct, every field inside `T` must implement `BeamConditional` or be a nested `ConditionalOnAll` / `ConditionalOnAny` group (`AnnotationSchemaError`), and every grouped `BeamConditional` must resolve to a unique registered `BeamConditionEvaluator` (`InvalidType`).
- **Empty groups**: Empty groups (such as `ConditionalOnAll[struct{}]` or `ConditionalOnAny[struct{}]`) are ignored as if they were not declared.
- **Custom evaluators**: Existing `BeamConditionEvaluator` implementations that read tags via `DefaultTypeCache` (`Parse`, `FindFieldWithAnnotation`, `FindFieldForInterface`) work inside `ConditionalOnAll` and `ConditionalOnAny` automatically (grouped evaluation wraps `beam` in a scoped `Beam` whose `AnnotatedType()` exposes the individual condition field). Custom evaluators that compare `beam` identity (for example against `container.FindBeams(...)`) or rely on raw `reflect` struct inspection (such as checking `reflect.StructField.Anonymous`) **must** implement `FieldBeamConditionEvaluator` (`EvaluateFieldCondition(beam Beam, field *reflect.StructField, container InitializingContext) (bool, Error)`), which receives the original `beam` unmodified along with the exact `*reflect.StructField`. Any custom `BeamConditional` that queries the live registry via `InitializingContext.FindBeams` should also embed `PostEventFilter` so it runs in pass 2 after ordinary pass-1 pruning.

## 4. The Application Entrypoint

In your `main.go`, you bring it all together: set the active profiles, load the configuration using a filesystem object (`fs.FS`),
and use an underscore import to ensure your isolated packages are compiled into the binary.

```go
// main.go
package main

import (
    "os"

    // 3rd-Party packages for main
    flag "github.com/spf13/pflag"

    // Rays
    "github.com/BeamFoundry/rays"

    // Application package imports
    // Blank import ensures the package is compiled and visible to the scanner
    _ "myrepo/myapp/services"
)

var profiles []string = []string{}

func main() {
    // Parsing flags
    flag.StringSliceVarP(&profiles, "profile", "p", []string{}, "Profile(s) to use, default : none")
    flag.Parse()

    // Getting rays ApplicationContext
    ctx := rays.ApplicationContext()

    // Tell the container we are running in production
    ctx.SetActiveProfiles(profiles)

    // Load configuration from the "config" directory.
    // This will load both "application.yaml" AND "application-prod.yaml"
    if stat, err := os.Stat("config"); os.IsExist(err) && stat.IsDir() {
        ctx.AddConfigFS(os.DirFS(config))
    }
  }

    // Initialize Container
    if err := ctx.Initialize(); err != nil {
        err.LogErrorWithStackTrace()
        os.Exit(1)
    }

    // Finally Call run
    ctx.Run()
}
```
