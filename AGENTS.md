# AGENTS.md — BeamFoundry Rays Guide

This guide summarizes the architecture, conventions, and core APIs of **BeamFoundry Rays** (`github.com/BeamFoundry/rays`, Go 1.27+), a Spring-inspired Inversion of Control (IoC) and Dependency Injection (DI) framework for Go.

---

## General Conventions

- **Dot Imports for Core & Lang**: Application and module code conventionally dot-imports `pkg/core` and `pkg/lang` so
  stereotypes, annotations, and language helpers read like keywords:
  ```go
  import (
      . "github.com/BeamFoundry/rays/pkg/core"
      . "github.com/BeamFoundry/rays/pkg/lang"
  )
  ```
- **Preventing Compiler Dead-Code Stripping**: Because Rays discovers Beams via runtime reflection, the Go
compiler/linker may strip unreferenced `Stereotype` structs unless explicitly retained. Always keep Beams reachable
using either:
  1. A package-level static assertion:
     ```go
     var _, _ = any(&MyService{}).(Stereotype)
     ```
  2. The `stereotyper` tool, which generates `zz_stereotype.go` in each package containing a `Stereotype`:
     ```bash
     go get -tool github.com/BeamFoundry/rays/cmd/stereotyper
     go tool stereotyper
     ```
- **Encapsulation**: Rays injects directly into **private (unexported)** struct fields via reflection. Prefer keeping
injected dependencies and `ConfigurationProperties` fields unexported.

---

## 1. Framework Initialization in `main`

Application bootstrapping is performed in `main.go` using `rays.ApplicationContext()`, which returns a `core.ContainerConfiguration`.

### Blank-Importing Modules and Packages

Underscore-import (`_`) both external Rays modules and your own application packages in `main.go` so that:
1. Each module's `init()` runs (e.g., registering default embedded YAML configs via `internal/autoconfig`).
2. All `Stereotype` structs in isolated packages are compiled into the binary and visible to the runtime scanner.

### Configuration Files (YAML, JSON, `.properties`), Profiles, and `internal/autoconfig/config`

- **Supported Formats & Precedence**: `AddConfigFS` and `AddDefaultConfigFS` load YAML (`.yaml` / `.yml`), JSON object
  (`.json`, preserving integer/uint64 precision), and UTF-8 Java `.properties` (`.properties`) files via discovered
  `core.ConfigurationParser` and `core.KeyValueConfigurationParser` implementations:
  - **Layer Precedence (lowest to highest)**: `AddDefaultConfigFS` (base only) → `LoadDefaultConfig*` → `CopyDefaultConfig*`
    duplicators → Base application config (`LoadConfig*` + `AddConfigFS` base files) → Active profile configs (in
    declaration order, `LoadConfigForProfile*` + `AddConfigFS` profile files) → `AddOverride(key, value)`.
  - **Multi-FS & Format Precedence**: Later `AddConfigFS` (or `AddDefaultConfigFS`) registrations beat earlier ones
    regardless of format. Within the same filesystem and layer, format order is **`JSON < YAML < custom
    ConfigurationParser < Properties < custom KeyValueConfigurationParser`**.
  - **Java `.properties` Semantics**: Built-in UTF-8 parser supports `#`/`!` comments, `=`/`:`/whitespace separators,
    `\` line continuations, standard Java escapes (`\t`, `\n`, `\r`, `\f`, `\\`, `\uXXXX` including UTF-16 surrogate
    pairs), and verbatim values (no parse-time `${...}` expansion). `.properties` files can define brand-new keys
    standalone **and** replace existing YAML/JSON keys case-insensitively in place (preserving original key casing),
    index/extend slices with attached `books[0].title` or dotted `books.0.title` paths, use unescaped non-word segment
    characters (such as hyphens or slashes, e.g. `server.max-conns=10`) or Java escapes (such as `\.`, `\:`, `\=`,
    escaped spaces, `\[`, `\]`, `\u005B`, `\u005D`, or `\\`) automatically canonicalized into bracketed Rays segments
    (`[max-conns]`, `[a.b]`, `[a\[b\]]`, `[a\\b]`)—bracketed Rays path segments support strict backslash escaping for
    literal `[`, `]`, and `\` (`\[`, `\]`, `\\`, rejecting unescaped `[` and unknown escapes with `InvalidPathError`),
    while unescaped brackets in `.properties` retain structural Rays syntax (`books[0]`, `[a.b]`, with malformed
    unescaped brackets such as `port]=8080` or `[a[b]]=1` still returning `InvalidPathError`)—and bind
    comma-separated values into scalar slices (e.g. `app.brokers=a,b` → `[]string`, also supported for whole-slice
    `AddOverride`). Structural conflicts (e.g. `a=1` and `a.b=2`, or `a.foo=1` and `a[0]=2`) return an error during
    `InitConfig()`.
- **Profile Suffix Convention & Filename Rules**: For **application** configuration files loaded via `AddConfigFS`,
  files follow `<name>.<ext>` (always loaded) and `<name>-<profile>.<ext>` (loaded on top when `<profile>` is active,
  overriding base values) for `.yaml`, `.yml`, `.json`, and `.properties`. The loader matches base names against
  `[a-z][a-zA-Z0-9_]*`, splits on the first hyphen (`-`), requires a non-empty profile after `-`, and anchors the
  extension at the end:
  - Base filenames must start with a lowercase letter (`a-z`) followed by optional letters, digits, or underscores
    (uppercase-leading, digit-leading, underscore-leading, or empty-profile names such as `App.yaml` or `app-.yaml` are
    silently skipped).
  - Base filenames must not contain hyphens — a hyphenated filename such as `my-app.yaml` is interpreted as a profile
    file for the `app` profile rather than an always-loaded base file.
  - Profile-specific loading applies only to application configs (`AddConfigFS`). `AddDefaultConfigFS` only loads base
    files without a profile suffix (files such as `config-test.yaml` or `config-test.properties` are skipped).
- **Activating Profiles via `rays.profiles.active`**: When no profiles are set via `SetActiveProfiles` (or an empty
  slice is passed), `Config.InitConfig()` checks `rays.profiles.active` (a comma-separated string, trimmed and
  deduplicated) before merging profile configs, so profile-specific `rays.logging` and `rays.scheduler` overrides apply
  on the first bootstrap pass. Precedence (highest to lowest):
  1. Non-empty `SetActiveProfiles(...)`
  2. `AddOverride("rays.profiles.active", "...")` (works even if absent from base config; `""` clears config profiles)
  3. Base application config (`AddConfigFS` base YAML/JSON/Properties files / `LoadConfig` / `LoadConfigAt`)
  - `rays.profiles.active` is stripped and ignored in default configs (`AddDefaultConfigFS` / `LoadDefaultConfig*`)
    and profile configs (profile YAML/JSON/Properties files / `LoadConfigForProfile*`).
- **Module / Autoconfig Convention (`internal/autoconfig/config`)**: Rays itself and Rays extension modules place their
  default YAML configuration files in `internal/autoconfig/config/`.

  Inside the `rays` module itself, `internal/autoconfig/autoconfig.go` embeds `config` (`logging.yaml`,
  `localization.yaml`, `scheduler.yaml`) into an exported `FS embed.FS`, which `boot.NewBootLoader()` registers via
  `AddDefaultConfigFS` so embedded defaults are available even in packages/tests that do not import the root `rays`
  package.

  Inside an external extension module (external modules **cannot** import `github.com/BeamFoundry/rays/internal/container`
  due to Go's `internal` package visibility rules, so they must use `rays.ApplicationContext()`):
  ```go
  package autoconfig

  import (
      "embed"
      "github.com/BeamFoundry/rays"
  )

  //go:embed config/*.yaml
  var configFS embed.FS

  func init() {
      _ = rays.ApplicationContext().AddDefaultConfigFS(configFS)
  }
  ```
  Default configs added via `AddDefaultConfigFS` / `LoadDefaultConfig` / `LoadDefaultConfigAt` are preserved across
  container resets in tests (with `LoadDefaultConfig*` taking precedence over `AddDefaultConfigFS`), except that
  `Config.Reset` removes top-level `test` defaults and removes filesystems whose root contains a `testdata` directory
  from `defaultConfigFS`.
- **Application Config & Overrides**: Applications load their own YAML files (embedded `embed.FS` or local directories
  via `os.DirFS`) with `ctx.AddConfigFS(...)`, set active profiles with `ctx.SetActiveProfiles(...)`, and apply
  inline/environment overrides with `ctx.AddOverride(key, value)` (conventionally mapping `RAYS_*` and `APP_*` env vars to
  lowercase dot-separated keys, e.g., `RAYS_LOGGING_LEVEL=DEBUG` → `rays.logging.level=DEBUG`).

### `Initialize()` and `Run()`

```go
package main

import (
    "os"

    flag "github.com/spf13/pflag"
    "github.com/BeamFoundry/rays"

    // Underscore-import external Rays modules to trigger their autoconfig init()
    _ "github.com/BeamFoundry/rays-fiber"
    _ "github.com/BeamFoundry/rays-orm"

    // Underscore-import application packages so their Stereotypes are linked in
    _ "myrepo/myapp/pkg/config"
    _ "myrepo/myapp/pkg/services"
)

func main() {
    var profiles []string
    var configDirs []string
    var overrides map[string]string

    flag.StringSliceVarP(&profiles, "profile", "p", nil, "Active profile(s)")
    flag.StringSliceVarP(&configDirs, "config", "c", nil, "Additional config directories")
    flag.StringToStringVar(&overrides, "override", map[string]string{}, "Key=value config overrides")
    flag.Parse()

    ctx := rays.ApplicationContext()

    // 1. Activate profiles and load configuration FS (embedded and/or local)
    if len(profiles) > 0 {
        _ = ctx.SetActiveProfiles(profiles)
    }
    for _, dir := range configDirs {
        if stat, err := os.Stat(dir); err == nil && stat.IsDir() {
            _ = ctx.AddConfigFS(os.DirFS(dir))
        }
    }
    for k, v := range overrides {
        _ = ctx.AddOverride(k, v)
    }

    // 2. Initialize: boots config/logging, scans stereotypes, filters conditionals,
    //    instantiates, injects, runs PostConstruct hooks, and executes InitializingTasks.
    if err := ctx.Initialize(); err != nil {
        err.LogErrorWithStackTrace()
        os.Exit(1)
    }

    // 3. Run: starts ScheduledTasks and BeamRunners, blocks until completion or SIGINT/SIGTERM,
    //    then runs graceful teardown (Scheduler stop -> PreDestroy -> Shutdown).
    ctx.Run()
}
```

---

## 2. Special `lang` Types (`pkg/lang`)

### `Optional[T]`

Represents a value that may or may not be present (used both in domain code and for optional DI fields).

- **Constructors**: `OptionalOf(val)` (returns empty if `val` is a nil pointer/interface),
  `OptionalOfNullable[T](anyVal)`, `OptionalEmpty[T]()`.
- **Methods**: `Get() (T, bool)`, `IsPresent() bool`, `IsEmpty() bool`, `IfPresent(func(T))`, `IfPresentOrElse(func(T),func())`,
  `OrElse(T) T`, `OrElseGet(func() T) T`, `Map(func(T) T) Optional[T]`, `FlatMap(func(T) Optional[T]) Optional[T]`.

```go
if val, ok := opt.Get(); ok {
    // use val
}
opt.IfPresent(func(v *Tracer) { v.Flush() })
```

### `Error` (and `Exception` alias)

Implements standard Go `error` while capturing a name, message, caller stack trace, and structured key-value attributes,
integrated directly with Rays logging.

- **Constructors**:
  - `NewError(name, message string, args ...any) *DefaultError`
  - `NewWrappedError(name string, err error, args ...any) Error`
  - `NewErrorFrom(err error) Error` (name defaults to `"WrappedError"`)
- **Attributes & Logging**:
  - `err.AddAttribute(key, value)` / `err.AddAttributes(kv...)` (does not return `err`, not chainable)
  - `err.LogError(args...)`, `err.LogErrorWithStackTrace(args...)`, `err.Log(level, args...)`, `err.LogWithStackTrace(level, args...)`
  - `err.Name()`, `err.Message()`, `err.PrintStacktrace(w)`
- **Try / Catch / Raise Helpers** (for structured panic recovery and concise procedural error flow):
  - `Try(try func(), catches ...ErrorHandler) Error` — recovers panics (wrapping non-`Error` panics as `PanicError`).
  - `Catch[E Error](func(E) Error)` — matches by Go error type.
  - `CatchName(name string, func(Error) Error)` — matches by `err.Name()`.
  - `Finally(func())` — always runs after `try`.
  - `RaiseErr(err error) bool` / `RaiseVal[T](val T, err error) T` — panics if `err != nil`, intended for use inside `Try`.

```go
func (s *UserService) Save(u *User) Error {
    return Try(func() {
        data := RaiseVal(json.Marshal(u))
        RaiseErr(s.write(data))
    }, CatchName("DatabaseError", func(e Error) Error {
        e.LogError("user", u.ID)
        return e
    }), Finally(func() {
        s.cleanup()
    }))
}
```

### `Enum[T]`

Type-safe enumerations that natively implement `fmt.Stringer`, `encoding.TextMarshaler`/`TextUnmarshaler` (so they bind
directly in `ConfigurationProperties`), `json.Marshaler`/`Unmarshaler`, and `sql.Scanner`/`driver.Valuer`.

- **Declaration** (either type alias or embedded):
  ```go
  type LogLevels struct {
      DEBUG, INFO, ERROR Enum[LogLevels]
  }
  type LogLevel = Enum[LogLevels]
  var LogLevelValues = LogLevel{}.New()

  // Or embedded form:
  type Status struct {
      Enum[Status]
      PENDING, ACTIVE, CLOSED Enum[Status]
  }
  ```
- **Initialization & Comparison**: Always call `.New()` on the enum type before reading variants (e.g.,
  `LogLevel{}.New().DEBUG` or package-level `LogLevelValues.DEBUG`). Supports direct `==`, `Compare(other)`, `Ordinal()`,
  `Name()`, `String()`, and `From(text)`.
- **Serialization Customization**:
  - Embed `LowerEnumStringer[T]` or `TitleEnumStringer[T]` (or implement `EnumStringer[T]`) on the container struct to customize `String()` / text / JSON output.
  - Add `` `Enum:"Ordinal"` `` tag on enum fields to serialize as zero-based integers (`0`, `1`, ...).

---

## 3. Beams and the `Stereotype` Marker Interface (`pkg/core`)

A **Beam** is any object managed by the Rays IoC container. Structs become Beams by embedding a marker interface derived from `Stereotype`.

### Core Stereotypes & Initialization Order

`Stereotype` is the base marker interface (do not embed it directly; embed one of its specializations). All stereotypes
are singletons by default and have their `PostConstruct` hooks invoked in this deterministic order:

1. `ConfigurationProperties` — binds YAML config subtrees to struct fields.
2. `Configuration` — factory struct whose public methods provide additional Beams (child Beams).
3. `Component` — generic singleton Beam.
4. `Repository` — data access object (used by persistence connectors).
5. `Service` — business logic layer.
6. `Controller` — web handler/controller (used by web connectors).
7. `Application` — application entrypoint stereotype (required by `BeamRunner`).
8. Any other custom `Stereotype` Beams, followed by any remaining Beams.

Embed `IgnoreScanning` to exclude a stereotyped struct from automatic scanning.

### The `@:"Inject"` Struct Tag

Mark private (or public) fields with `` `@:"Inject"` `` (alias: `` `@:"Autowired"` ``) to wire dependencies.

- **Pointer or Interface Only**: Inject into struct pointers (`*MyService`) or interfaces (`PaymentGateway`), never concrete struct values.
- **Optional Injection (`Optional[T]`)**: Wrap a dependency in `lang.Optional[*T]` or `lang.Optional[I]`. If no matching
  Beam exists, the container injects an empty `Optional` instead of failing initialization.
- **Slice Injection (`[]T`)**: Populates the slice with all registered Beams assignable to `T` (`[]*Impl` or `[]Interface`). Empty slice if none match.
- **Map Injection (`map[string]T` and `map[string][]T`)**:
  - Default key is each Beam's `Qualifier` attribute.
  - Group by another `BeamAttribute` using `Inject` options inside braces:
    - `` `@:"Inject{GroupBy=Server}"` `` — keys by the `Server` attribute (Beams without that attribute are skipped).
    - `` `@:"Inject{GroupBy=Server,Default=secondary}"` `` — Beams lacking `Server` fall back to `"secondary"`.
  - If multiple Beams resolve to the same map key, use `map[string][]T` (a `map[string]T` with key collisions fails initialization).
- **Attribute Filtering & Placeholder Interpolation**: Restrict single or multi-injection by `BeamAttribute` values,
  with `${path}` / `${path:default}` configuration placeholder resolution in both `Inject{...}` options and attribute
  payloads:
  - `` `@:"Inject,Qualifier{gcp}"` ``
  - `` `@:"Inject,Qualifier{${app.storage.selected:aws}}"` ``
  - `` `@:"Inject,Server{primary}"` ``
  - Non-`Inject` attribute payloads are scanned opaquely (`ParseAtTagRaw`) so literal qualifiers containing `=`, `,`,
    or balanced `{...}` (e.g. `Qualifier{tenant=blue}`, `Qualifier{east,}`, `Qualifier{tenant{blue}}`) are preserved
    verbatim alongside placeholder interpolation, while `Inject{...}` / `Autowired{...}` options are strictly validated.
  - Embedded dependency interfaces explicitly tagged `@:"Inject"` / `@:"Autowired"` are injected; embedded marker
    interfaces carrying struct-level `@` tags (such as ``Cacheable `@:"${app.cache.users}"` ``) are skipped by DI.

```go
type NotificationDispatcher struct {
    Service
    primaryStore *Storage                      `@:"Inject"`                                     // resolves Primary if multiple
    backupStore  *Storage                      `@:"Inject,Qualifier{gcp}"`                       // specific Qualifier
    tracer       Optional[*DatadogTracer]      `@:"Inject"`                                     // optional Beam
    allHandlers  []CommandHandler              `@:"Inject"`                                     // all matching Beams
    byQualifier  map[string]CommandHandler     `@:"Inject"`                                     // keyed by Qualifier
    byServer     map[string][]CommandHandler   `@:"Inject{GroupBy=Server,Default=secondary}"`    // grouped by Server
}
```

### `ConfigurationProperties` (Property Mapping & Validation)

Embed `ConfigurationProperties` with a dot-separated `Name` tag pointing to the YAML subtree:

```go
type KafkaConfig struct {
    ConfigurationProperties `Name:"app.kafka"`

    brokers []string      `validate:"gt=0,dive,hostname_port"`
    timeout time.Duration `validate:"gt=100ms"`
    retry   bool
}
```

- **Exact Case Parity**: Fields must be private (lowercase) and match YAML keys **exact same-case 1-to-1**. Standard
  `yaml:"..."` tags are **not honored**.
- **Supported Types**: All numeric types, `bool`, `string`, `*string`, `time.Duration` (parsed via
  `time.ParseDuration`), nested structs & struct pointers, structs implementing `encoding.TextUnmarshaler` (including
  `lang.Enum[T]`), slices of primitives, nested structs, or maps with scalar/convertible values (excluding slices of
  `encoding.TextUnmarshaler` / `lang.Enum[T]` structs, whose scalar YAML elements are skipped during slice binding, and
  slices of maps whose value type is a nested struct or nested map such as `[]map[string]Book`), and maps keyed by
  `string` or `encoding.TextUnmarshaler`:
  - Maps keyed by `string` support scalar/convertible values (including `map[string][]byte` bound from YAML string
    values via `convert`, and value-typed `encoding.TextUnmarshaler` structs such as `map[string]Color` or
    `map[string]LogLevel`), nested structs, struct pointers, and nested maps — excluding slice value types that require
    element-wise conversion (e.g., `[]string`, `[]int`) and pointer-receiver `encoding.TextUnmarshaler` values such as
    `map[string]*Color` (which take the struct-pointer binding path and are not bound from YAML text via
    `UnmarshalText`). When the map value is a struct, struct pointer, or nested map, keys must be valid `GetSubConfig`
    path segments (`[[:word:][:space:].]+` / `\w+`): keys containing characters such as hyphens (e.g., `a-b`) are split
    and may be omitted — or, when both `a-b` and nested `a.b` exist, binding may populate `a-b` with the nested `a.b`
    value — and keys producing no path tokens (such as `-`) can panic.
  - Maps keyed by `encoding.TextUnmarshaler` support scalar/convertible values only (including `[]byte` from YAML string
    values via `convert`, and value-typed `encoding.TextUnmarshaler` structs, not pointer-receiver
    `encoding.TextUnmarshaler` pointers) — non-`string` `TextUnmarshaler` keys are not supported when the map value is a
    nested struct, struct pointer, or nested map.
- **Validation**: Uses `github.com/go-playground/validator/v10` via `validate:"..."` tags. Internally, Rays builds an
  exported shadow struct via reflection so private fields can be validated. In **cross-field** validation tags (e.g.,
  `gtfield=...`), reference the capitalized field name; reported validation errors still display the original private
  field name.
- **Runtime Environment Access**: Inject `core.Environment` (`ActiveProfiles()`, `ConfigValue(path)`,
  `ConfigUnmarshall(path, obj)`) when dynamic config access is needed.

### `Configuration` (Providing Legacy / External Struct Pointers & Interfaces)

Use `Configuration` to register third-party structs (e.g., `*sql.DB`, `*gorm.DB`) or interface implementations that do
not embed a Rays `Stereotype`.

- **Factory Methods**: Any public method (excluding `New`) returning either `T` or `(T, error)` / `(T, lang.Error)`
  where `T` is a `*Struct` or an `Interface` registers `T` as a child Beam:
  - Returning `nil` for a single-return method skips registering that Beam.
  - Returning a non-nil `error`/`Error` in a two-return method aborts container initialization.
  - Returned structs also undergo field injection and lifecycle hooks.
- **Method-Level Attributes (`Qualifier`, `Primary`, `Server`, custom `BeamAttribute`)**:
  - Default `Qualifier` is the method name with its first letter lowercased.
  - Override attributes by adding an **anonymous struct** (by value or pointer) as the **first parameter**:
    ```go
    func (c *CloudConfig) PrimaryStorage(
        _ struct {
            Primary
            Qualifier `Name:"aws"`
        },
    ) (*Storage, error) {
        return NewAWSStorage()
    }
    ```
  - **Custom & Derived `BeamAttribute`**: Define a marker interface embedding `BeamAttribute` and an evaluator struct
    embedding that interface and implementing `BeamAttributeEvaluator`
    (`EvaluateBeamAttribute(beam Beam) (string, Error)`), retained with
    `var _, _ = any(&MyEvaluator{}).(BeamAttributeEvaluator)`.
    - To derive a specialized attribute from an existing `BeamAttribute` (single-parent chain only, e.g. `FiberServer`
      embedding `Server`), declare a distinct unexported marker method (e.g. `_FiberServer()`) and optionally implement
      `DerivedBeamAttributeEvaluator` (`EvaluateParentBeamAttribute(beam Beam) (string, Error)`). `BeamBuilder.Build()`
      evaluates the derived attribute first, then its unique direct parent resolved among `BeamAttribute`s with a
      registered `BeamAttributeEvaluator` (intermediate interfaces without an evaluator are transparent), chaining
      upward while parent evaluators also implement `DerivedBeamAttributeEvaluator`. Returning `""` or an `Error` from
      `EvaluateParentBeamAttribute`, embedding conflicting hierarchy or sibling attributes (e.g. `Server` +
      `FiberServer`, or `FiberServer` + `EchoServer` both writing `"Server"`), or deriving from multiple direct parent
      `BeamAttribute`s fails `BeamBuilder.Build()` with an `Error`. Derived or wrapper attributes without their own
      evaluator are skipped (use a Go type alias if an alias is desired).
- **Method-Level `Inject` Support**:
  - The anonymous first-parameter struct can also declare `@:"Inject"` fields (and embed inner structs with
    `InnerBeamPostConstruct`). Rays creates and injects this struct before invoking the factory method:
    ```go
    func (c *StorageConfig) ReplicatedStorage(
        deps struct {
            Qualifier `Name:"replicated"`
            primary   *Storage `@:"Inject,Qualifier{aws}"`
            backup    *Storage `@:"Inject,Qualifier{gcp}"`
        },
    ) *Storage {
        return NewReplicatedStorage(deps.primary, deps.backup)
    }
    ```
- **Prototype Factory Methods**: Adding `ctx context.Context` as the parameter (alone, or as the second parameter after
  the anonymous struct) automatically registers the provided Beam with `PROTOTYPE` scope and passes the creation
  `context.Context` on every request-time invocation (e.g., via `Foundry[T].Forge(ctx)`). Note that during
  `Container.Initialize()`, Rays invokes each prototype factory directly with `context.Background()`, and direct
  injection into a singleton Beam can also invoke the factory during initialization with a context derived from
  `context.Background()` (which may carry parent metadata such as `PrototypeContextParentType` /
  `PrototypeContextParentInstance`, but has no request data). Prototype factories must therefore handle missing request
  data on both direct startup calls and startup singleton-injection calls, and return a non-nil default/placeholder
  instance on startup so the container does not unregister the Beam and make it unavailable to later requests.

### Conditionals (`BeamConditional`)

Conditionals control whether a Beam is registered. They can be embedded on any `Stereotype` struct **and** inside the
anonymous first-parameter struct of a `Configuration` factory method.

- **Inheritance**: If a `Configuration` struct's own condition fails, none of its factory methods are registered. If a
  factory method has no anonymous struct parameter, it inherits conditionals from its parent `Configuration` struct.
- **Built-in Conditionals** (all support `${path}` and `${path:default}` configuration placeholder interpolation):
  - `ConditionalOnProfile` — matches if any comma-separated profile expression in `Name`, `Profile`, or `Profiles` tag
    evaluates to true (OR semantics). Prefix a profile with `!` to negate it (matches when that profile is not active):
    e.g., ``ConditionalOnProfile `Name:"dev,!prod"` `` matches if `dev` is active OR `prod` is not active. Bare
    `ConditionalOnProfile` with no profile tag returns `true`; an explicitly declared profile expression that resolves
    to blank/whitespace returns `false`.
  - `ConditionalOnProperty` — checks `Name:"path.to.prop"`:
    - Bare `ConditionalOnProperty` with no `Name` tag returns `true`; an explicitly declared `Name` that resolves to
      blank/whitespace falls back to `MatchIfMissing` (`false` by default).
    - Without `HavingValue`: matches if present and not `"false"` (using `strconv.ParseBool`; non-bool values evaluate to `true`).
    - With `HavingValue:"val"`: matches if property equals `"val"` (an explicit `HavingValue` resolving to `""` checks
      equality against `""` rather than falling through to `ParseBool`).
    - With `MatchIfMissing:"true"`: matches when the property is absent (defaults to `false`).
  - `ConditionalOnMissingBeam` — implements `PostEventFilter` so it runs *after* all other conditionals; registers the
    Beam only if no other Beam of the same type is registered (ideal for defaults/fallbacks).
  - `ConditionalOnCGO` / `ConditionalOnNoCGO` — checks build `CGO_ENABLED` setting.
  - `ConditionalOnAll[T]` / `ConditionalOnAny[T]` — group multiple `BeamConditional` markers (and/or nested
    `ConditionalOnAll` / `ConditionalOnAny` groups) inside non-cyclic struct type `T` with logical AND (`All`) or OR
    (`Any`) semantics. Fields inside `T` may be anonymous, blank (`_`), or named (allowing repeated conditions such as
    two `_ ConditionalOnProperty` entries); empty groups are ignored as if not declared, and every grouped condition
    must resolve to a unique `BeamConditionEvaluator`. Multiple groups and direct top-level `BeamConditional` markers on
    a Beam are combined with logical AND; ordinary conditions are partially evaluated in pass 1 so definitely-false
    Beams are rejected before `PostEventFilter` fallbacks run in pass 2.
- **Extensibility**: Implement custom conditionals via a `BeamConditional` marker interface + a `BeamConditionEvaluator`
  (`EvaluateBeamCondition(beam Beam, container InitializingContext) (bool, Error)`), and implement
  `FieldBeamConditionEvaluator` (`EvaluateFieldCondition(beam Beam, field *reflect.StructField, container InitializingContext) (bool, Error)`)
  when inspecting `beam` identity or raw `reflect.StructField` metadata inside groups. Custom conditionals that query the
  live registry via `InitializingContext.FindBeams` should embed `PostEventFilter` so they run in pass 2 after ordinary
  pass-1 pruning.

### `Prototype` Scope and `Foundry[T]`

Use `Prototype` when a fresh instance is needed per injection or per request/operation (e.g., HTTP request state, loggers).

- **Declaration**: Embed `Prototype` (or ``BeamScopeAnnotation `Name:"Prototype"` ``) alongside a `Stereotype` (e.g.,
  `Component`), or define a `Configuration` method accepting `context.Context`.
- **Direct Injection**: Injecting a Prototype Beam into a field creates a new instance for that field.
- **On-Demand Creation via `Foundry[T]`**: Inject `Foundry[*MyProto]` (or `Foundry[MyInterface]`) and call
  `foundry.Forge(ctx)` to construct, inject, and initialize a fresh instance per call:
  ```go
  type SessionState struct {
      Component
      Prototype
      userID string
  }

  func (s *SessionState) WithContext(ctx context.Context) Error {
      if id, ok := ctx.Value("userID").(string); ok {
          s.userID = id
      }
      return nil
  }

  type AuthMiddleware struct {
      Service
      sessions Foundry[*SessionState] `@:"Inject"`
  }
  ```
- **Context Propagation**: Rays enriches `ctx` with `PrototypeContextParentType` (`reflect.Type`),
  `PrototypeContextParentInstance` (`any`), and for nested prototypes `PrototypeContextProxyType` /
  `PrototypeContextProxyInstance`.

### Beam Lifecycle Hooks & Execution Phases

1. **Phase 1 — Instantiation & Wiring**:
   - Calls optional `New() *T` constructor if defined.
   - Unmarshals and validates `ConfigurationProperties`.
   - Resolves and injects all `@:"Inject"` fields (supports circular dependencies between singletons).
2. **Phase 2 — Initialization**:
   - **Singleton Beams**:
     1. `InnerBeamPostConstruct.PostConstruct(parent any) Error` (on anonymous embedded structs)
     2. `BeamPostConstruct.PostConstruct() Error` (on the Beam itself)
   - **Prototype Beams** (on every forge or injection):
     1. `BeamPrototypeWithContext.WithContext(ctx context.Context) Error`
     2. `InnerBeamPostConstruct.PostConstruct(parent any) Error`
     3. `BeamPostConstruct.PostConstruct() Error`
   - **Startup Tasks (`InitializingTask`)**: After all `PostConstruct` hooks succeed, singleton `Stereotype` methods
     with signature `Method(_ struct{ InitializingTask })` (returning nothing, `error`, or `lang.Error`; no tags allowed)
     run concurrently in `rays.scheduler.pool` before `Initialize()` returns (controlled by `rays.scheduler.init.enabled`,
     default `true`; `rays.scheduler.init.exitAfter: true` exits cleanly in `Run()` for migration jobs).
3. **Phase 3 — Runtime (`ctx.Run()`)**:
   - **Scheduled Tasks (`ScheduledTask`)**: Void methods on singleton `Stereotype` Beams taking `_ struct{ ScheduledTask
     ... }` run when `rays.scheduler.enabled` is `true`. Supports `Cron` (6-field with leading seconds), `FixedRate`,
     `FixedDelay`, `InitialDelay`, or untagged/delay-only one-shot background execution.
   - **Long-Running Workers (`BeamRunner`)**: `Application` Beams (embedding `Application` or a stereotype derived from it) implementing `Run(wg *sync.WaitGroup)` are invoked (call `wg.Add(1)` before starting the worker goroutine and `defer wg.Done()` inside it, or use `wg.Go(...)`). Non-`Application` Beams defining `Run(wg *sync.WaitGroup)` are not `BeamRunner`s and are not invoked. For `Configuration` factory methods, the declared return type itself must satisfy `BeamRunner` (not only the returned concrete value).
4. **Phase 4 — Graceful Shutdown** (on `SIGINT`/`SIGTERM`, `BeamRunner` completion, `exitAfter`, `InitializingTask`
   failure, or `TestingContext.Shutdown()`):
   1. Task scheduler stops and waits for in-flight tasks.
   2. `BeamPreDestroy.PreDestroy() Error` runs on all initialized singleton Beams.
   3. `BeamShutdown.Shutdown() Error` runs on all initialized singleton Beams after all `PreDestroy` hooks finish.

### Inner Beam Support

Anonymous embedded structs inside a `Stereotype` Beam (or inside a `Configuration` method's anonymous struct parameter) act as **inner beams**:
- Their `@:"Inject"` fields are automatically injected by the container.
- If the embedded struct implements `InnerBeamPostConstruct` (`PostConstruct(parent any) Error`), Rays calls it with a
  pointer to the enclosing parent struct before the parent's `PostConstruct()`, enabling reusable base modules that
  inspect or enforce interfaces on their host Beam.
- Export the embedded struct type if its `InnerBeamPostConstruct` hook must run on interface-backed Beams (reflection
  requires `CanInterface()`).

### Declarative Annotation Tag Binding & Placeholders (`pkg/core.TypeCache`)

Extension modules (such as `rays-cache` or `rays-messaging`) and application code can bind custom struct-level marker
interfaces (which do **not** need to embed `BeamAttribute`) and member-level `@` tags directly into exported Go structs
with `${...}` configuration placeholder interpolation, direct YAML config object binding, and automatic localized
validation via `DefaultTypeCache`:

- **Struct-Level Binding** (embedded marker interfaces on a Beam struct):
  - `DefaultTypeCache.BindAnnotation[A](reflectType, dst) (present bool, err Error)` — exact embedded marker interface `A`.
  - `DefaultTypeCache.BindAnnotationForInterface[I](reflectType, dst) (present bool, err Error)` — first embedded marker
    interface implementing `I`.
  - `DefaultTypeCache.BindField(field, dst) (present bool, err Error)` — binds tags directly from a `*reflect.StructField`.
  - Passing `dst == nil` performs a marker-only presence check and rejects any struct tags on the embedded field.
  - Supports three equivalent / combinable tag syntaxes on the embedded marker:
    1. Direct Go tags: ``Cacheable `Name:"users" TTL:"5m" L2:"redis:primary" TxAware:"true" CloneMode:"AUTO"` `` (empty
       direct bool tag `TxAware:""` sets `true`).
    2. `@` shorthand: ``Cacheable `@:"Name=users,TTL=5m,TxAware,CloneMode=AUTO"` ``.
    3. Direct config object binding (combinable with inline `,Key=val` or direct tags):
       ``Cacheable `@:"${app.cache.users}" L2:"${app.cache.l2:redis:primary}"` `` or
       ``Cacheable `@:"${app.cache.users},TTL=2m"` ``.
    - Duplicate explicit keys across `@` and direct struct tags (or duplicate `@` tags) return `AnnotationTagError`.
- **Member-Level `@` Binding**:
  - `DefaultTypeCache.BindMember(field, name, dst) (present bool, err Error)` — scans `@` with `ParseAtTagRaw` first and
    validates entries (`ParseAtEntries`) only on annotations matching `name`, so unrelated opaque DI qualifiers on the
    same field (e.g. `@:"Inject,Qualifier{east,},CacheSkip"`) do not interfere.
  - Supported `dst` forms:
    - `nil` — marker-only presence check (e.g. `@:"CacheSkip"`); errors if `{...}` arguments, `${path}`, or duplicates
      are present.
    - `*S` — binds a single occurrence into struct pointer `*S` (errors if `name` appears more than once).
    - `*[]S` or `*[]*S` — binds repeated occurrences (e.g. `@:"CacheEvict{Key=a},CacheEvict{Key=b}"`).
  - Supports direct config object binding with optional `{...}` overrides:
    `` `@:"Cache${app.cache.methods.findByEmail}{CacheNil}"` ``.
  - Low-level tag helpers: `ParseAtTag(raw)`, `ParseAtTagRaw(raw)`, `ParseAtEntries(rawBody)`, `ParseStructAtTag(raw)`,
    and `DefaultTypeCache.ResolveTagValue(raw)`.
- **Target Struct Rules, Conversion & Validation**:
  - **Exported fields only** at root and recursively (nested leaf `encoding.TextUnmarshaler` fields such as `time.Time`
    and `lang.Enum[T]` are exempt; root targets implementing `encoding.TextUnmarshaler` still enforce exported fields).
  - **Defaults & Unknown Keys**: Unknown tag keys return `AnnotationTagError`; absent keys preserve pre-populated field
    values on `dst`.
  - **Booleans**: For `bool` / `*bool` fields, bare presence (`CacheNil`) or empty direct tag (`TxAware:""`) sets `true`;
    explicit `=false` sets `false`.
  - **Aliases & Single-Value Shorthand**: Add `` `alias:"Key,Name"` `` for alternate tag keys; add `` `alias:"_"` `` (or
    use a 1-field target struct) to allow bare positional values such as `@:"CacheEvict{findByEmail}"`.
  - **Inline Conversion**: Supports all `utils.ConvertFromString` scalar types (`string`, numeric, `bool`, `[]byte`,
    `time.Duration`, `encoding.TextUnmarshaler` / `lang.Enum[T]`), pointers to those types, and comma-separated slices
    (prefer single quotes like `` `@:"Cache{Tags='a,b'}"` `` in Go struct tags, or double the backslash in Go source—
    e.g. `` `@:"Cache{Note=hello\\,world}"` ``—because `reflect.StructTag` unquotes `"..."` before the `@` parser
    processes single-backslash escapes such as `\,`, `\}`, `\=`, `\\`, `\'`; cycle detection rejects non-progressing
    recursive pointer/slice conversions while keeping omitted fields and empty recursive slices valid).
  - **Direct Config Object Binding (`${config.path}`)**: Loads the map subtree at `config.path` via
    `Config.GetMapSubConfig` + `UnmarshalExported` (skipping unexported fields and preserving existing non-nil nested
    pointer state), mapping exported struct fields via `config:"..."` → `private:"..."` → acronym-aware `lowerCamelCase`
    (`Name`→`name`, `TxAware`→`txAware`, `TTL`→`ttl`, `L1Only`→`l1Only`, `HTTPServer`→`httpServer`). Explicit tag
    overrides are applied on top, and struct validation runs **once** at the end. Missing config sections error.
  - **Automatic Localized Validation**: Bound structs are validated automatically via the active `BootLoader`
    `MessageSourceValidator` (`rays.locale` / `rays.localization`, configured with `validator.WithRequiredStructEnabled()`
    and `config` > `private` > `json`/`form`/`xml`/`field` > `lowerCamelCase` field names), falling back to an English
    validator when running outside a booted container.
- **Configuration Placeholders (`${path}` / `${path:default}`)**:
  - Works automatically across `BindAnnotation*`, `BindField`, `BindMember`, `TypeCache.Parse*`, `BeamAttribute`s,
    `ConditionalOnProfile` / `ConditionalOnProperty`, and `@:"Inject,Qualifier{${...}}"`.
  - Supports inline interpolation (`"prefix-${app.env}"`), colons inside defaults (`${app.l2:redis:primary}`), and
    bracketed path segments (`${[a:b].c:fallback}`). Missing keys without a default return `AnnotationTagError`.
  - Resolved values and value-bearing conversion causes are omitted from `AnnotationTagError` diagnostics when values
    come from `${...}` placeholders or a custom `TagValueResolver` (logging only the unexpanded `tag` expression and
    target `type`).
- **Isolated Testing**: Construct an isolated cache with `NewTypeCache(WithTagConfigProvider(...), WithTagStructValidator(...), WithTagValueResolver(...))` when unit-testing annotation binding without booting a container.

```go
type Cacheable interface{ _Cacheable() }

type CacheableSpec struct {
    Name      string        `validate:"required"`
    L2        string        `config:"l2"`
    TTL       time.Duration `validate:"gt=0"`
    TxAware   bool
}

type CacheMethodSpec struct {
    TTL      time.Duration `validate:"gte=0"`
    CacheNil bool
    L1Only   bool
}

type CacheRepositoryBase struct {
    classSpec   CacheableSpec
    methodSpecs map[string]CacheMethodSpec
}

func (b *CacheRepositoryBase) PostConstruct(parent any) Error {
    rt := reflect.TypeOf(parent)
    spec := CacheableSpec{TTL: time.Minute} // pre-populated defaults preserved if omitted
    if _, err := DefaultTypeCache.BindAnnotation[Cacheable](rt, &spec); err != nil {
        return err
    }
    b.classSpec = spec
    b.methodSpecs = map[string]CacheMethodSpec{}
    for f := range rt.Elem().Fields() {
        var mSpec CacheMethodSpec
        if ok, err := DefaultTypeCache.BindMember(&f, "Cache", &mSpec); err != nil {
            return err
        } else if ok {
            b.methodSpecs[f.Name] = mSpec
        }
    }
    return nil
}
```

### Extensibility via `BeamProvider`

Custom stereotypes with specialized instantiation or multi-Beam registration (the same mechanism backing `Configuration`
and `ConfigurationProperties`) are implemented via `core.BeamProvider`:

```go
type MyStereotype interface {
    Component
    _MyStereotype()
}

type MyBeamProvider struct {
    MyStereotype // Associates this provider with MyStereotype
}

var _ BeamProvider = &MyBeamProvider{}
var _, _ = any(&MyBeamProvider{}).(BeamProvider)

func (p *MyBeamProvider) ProvideBeam(rt reflect.Type, ctx InitializingContext) (Beam, []Beam) {
    // Use NewBeamBuilder(rt), ctx.ConfigUnmarshall, ctx.GetInstance,
    // ctx.GetMethodAnnotedType, ctx.InjectMethodAnnotedValue, etc.
    builder, _ := NewBeamBuilder(rt)
    return builder.Build(), nil
}
```

---

## 4. `Logging` Interface (`pkg/core.Logging`)

Built on Go's `log/slog`, extended with `Trace` (`-8`) and `Fatal` (`12`) levels alongside `Debug` (`-4`), `Info` (`0`),
`Warn` (`4`), and `Error` (`8`). All levels offer standard and `*Context(ctx, msg, args...)` variants, plus `With`,
`WithGroup`, `Log`, and `LogAttrs`.

### Prototyped Per-Package / Per-Struct Injection

`Logging` is registered as a **Prototype Beam** (`LoggingConfiguration.Logger(ctx context.Context)`). When injected into
  a Beam (``logger Logging `@:"Inject"` ``), Rays reads `PrototypeContextParentType` / `PrototypeContextParentInstance`
  from `ctx` and returns a logger whose level is resolved from `rays.logging.loggers`:
- **Exact package**: `myrepo/myapp/pkg/config: DEBUG` (applies only to that package).
- **Package tree (trailing `/`)**: `myrepo/myapp/: INFO` matches subpackages under `myrepo/myapp/` (not the root
  `myrepo/myapp` package itself); include a separate exact-package key (`myrepo/myapp: INFO`) alongside
  `myrepo/myapp/: INFO` so both the package itself and its subpackages receive the configured level.
- **Specific struct**: `myrepo/myapp/pkg/service/PaymentService: TRACE` (applies only to `PaymentService`).

### Configuration & Pre-Declared Formats

Configured under `rays.logging`:

```yaml
rays:
  logging:
    level: INFO          # TRACE | DEBUG | INFO | WARN | ERROR | FATAL (default: INFO)
    handler: DEFAULT     # DEFAULT | TEXT | JSON | ECS | GELF | LOGSTASH | CUSTOM
    source: true         # Include reduced caller package/file/line (default: true)
    color: AUTO          # AUTO (TTY) | ON | OFF (default: AUTO)
    format: "..."        # Compiled AST pattern layout (used when handler: CUSTOM)
    loggers:
      myrepo/myapp: INFO
      myrepo/myapp/: INFO
      myrepo/myapp/pkg/service/PaymentService: TRACE
```

**Built-in Handlers**:
- `DEFAULT` — human-readable ANSI-styled console layout.
- `TEXT` — `logfmt` key-value output.
- `JSON` — compact standard JSON.
- `ECS` — Elastic Common Schema v1.2.0 JSON.
- `GELF` — Graylog Extended Log Format v1.1 JSON.
- `LOGSTASH` — Logstash JSON event format.
- `CUSTOM` — uses the compiled AST pattern layout engine (`%time`, `%level`, `%source`, `%msg`, `%host`, `%attr`, `%grp`, `%nl`, `%clr(...){styles}`).

**Handler Decoration**: Use `ctx.WrapLoggingHandler(func(next slog.Handler) slog.Handler { ... })` to wrap the active
handler (e.g., for OpenTelemetry/trace ID enrichment) across the root logger, `slog.Default()`, and all cloned per-type
loggers. Wrappers must be registered before initialization completes; later calls to `Container.WrapLoggingHandler` are
ignored.

---

## 5. Transaction Management (`pkg/core` & `pkg/tx`)

Rays provides goroutine-local transaction coordination (backed by `github.com/timandy/routine`) across multiple
persistence backends (e.g., SQL via `rays-orm` and MongoDB via `rays-data-mongo`) without threading `context.Context` or
transaction handles through service and repository signatures.

### `TransactionManager` (`pkg/core`)

`DefaultTransactionManager` (`pkg/tx`) is auto-configured by `internal/autoconfig` via `ConditionalOnMissingBeam` and
can be injected directly (``txManager TransactionManager `@:"Inject"` ``).

- **Goroutine-Local Context**: `SetContext(ctx)`, `GetContext() context.Context`, `ClearContext()` — independent of
  transaction lifecycle (bind once per request in HTTP middleware/controllers).
- **Declarative Transactions (Recommended)**:
  ```go
  func (s *OrderService) PlaceOrder(order *Order, audit *AuditEntry) Error {
      return s.txManager.Transactional(func() Error {
          if _, err := s.orderRepo.Save(order); err != nil {
              return err
          }
          if _, err := s.auditRepo.Save(audit); err != nil {
              return err
          }
          return nil
      })
  }
  ```
  Automatically runs `Start()`, commits on success, or rolls back on returned `Error`, panic, or any provider
  `SetError(err)`, and always calls `End()`.
- **Imperative Control**: `Start()`, `IsActive()`, `Commit()`, `Rollback()`, `defer End()`. (`End()` auto-rolls back if
  neither `Commit()` nor `Rollback()` was called.) `IsActive()` remains `true` until `End()` clears goroutine-local
  transaction state so lazy `Transactional[T].Get()` calls still fail closed through `Enlist(...)` after `SetError` or
  finalization. Providers commit sequentially and multi-provider commits are **not
  atomic**: if a provider's `Commit()` fails, earlier providers remain committed while rollback of the failing provider
  and any later uncommitted providers is **best-effort** — with `DefaultTransactionManager{}.New()`, rollback failures
  are logged only when a logger is injected (without one, `Commit()` returns the original commit error without logging
  the rollback error), and `End()` does not retry the rollback.
- **Lifecycle Hooks (`BeforeCommit`, `AfterCommit`, `AfterRollback`)**: All three require an active transaction
  (mirroring `Enlist(...)`: rejecting `nil`, inactive, errored, or finalized/committing/rolling-back states) and take
  `func() Error`.
  - `BeforeCommit`: runs **FIFO** (draining dynamically added hooks until empty) inside `Commit()` strictly before
    enlisted providers commit while the transaction is still active (allowing `Enlist` and registering additional
    hooks). Any returned `Error`, panic, `SetError`, or `Rollback` aborts commit, triggers rollback, discards
    `AfterCommit`, and preserves `AfterRollback` for `End()`.
  - `AfterCommit` (**FIFO**) and `AfterRollback` (**LIFO**): execute inside `End()` strictly **after** the transaction
    has finalized, `provider.End()` has been invoked on all enlisted providers (recovering any provider `End()` panic
    until cleanup and hooks finish before re-panicking — invoking `End()` and recovering a panic does not guarantee a
    panicking provider finished its own resource cleanup, so providers should defer thread-local removal), and
    goroutine-local transaction state has been removed (`IsActive() == false`, with `GetContext()` restored around each
    callback), so hooks can safely query repositories, bind nested contexts, or start fresh `Transactional(...)` blocks
    without affecting sibling hooks. `AfterCommit` runs only when all providers committed; `AfterRollback` runs whenever
    an unsuccessful transaction ends without committing (rollback is best-effort and earlier providers may remain
    committed if a later provider's `Commit()` failed). In `Transactional(...)`, `End()` runs before returning. Each
    hook, its panic conversion, and its error reporting are isolated (with typed-nil `Error` handling) so errors/panics
    are logged and isolated across remaining hooks without affecting an already-committed transaction.
- **Cross-Provider Error Propagation**: `SetError(err)` records the error and **immediately rolls back all enlisted
  providers** on the current goroutine; `Error()` retrieves it.

### `TransactionProvider` & `Transactional[T]` (`pkg/core`)

Persistence modules implement `Transactional[T]`, which embeds the non-generic `TransactionProvider` lifecycle interface:

```go
type TransactionProvider interface {
    Start() Error
    Commit() Error
    Rollback() Error
    End()
    SetError(err Error)
    Error() Error
}

type Transactional[T any] interface {
    TransactionProvider
    Get() *T
}
```

- **Lazy Enlistment**: Inside `Get() *T`, if no session is active in the provider's `routine.ThreadLocal[*T]` and
  `txManager.IsActive()` is `true`, the provider calls `txManager.Enlist(this)` (which calls `this.Start()` once for the
  goroutine) and returns the transactional handle; otherwise it returns a non-transactional handle bound to
  `txManager.GetContext()`.
- **Error Reporting**: Repositories report errors via `provider.SetError(err)` → `txManager.SetError(err)`, ensuring
  rollback across all participating stores even when a repository method does not return `Error`.

---

## 6. Testing Conventions (`pkg/testing`)

Rays integrates with **Ginkgo** and **Gomega** via `pkg/testing`, resetting the container automatically after each
`It()` block so singletons never leak between tests.

- Scanning is **disabled by default** during `go test`. Either:
  - Register targeted Beams explicitly with `AddBeamFor(&MyBeam{})`, and/or
  - Call `GetContainer().EnableScanning()` to scan all imported non-test `Stereotype` Beams.
- Inject test config with `GetContainer().LoadConfig(...)` / `LoadConfigAt(map[string]any{...}, "path")`.
- Boot with `Expect(GetContainer().Initialize()).NotTo(HaveOccurred())` and fetch wired instances via `GetBeamDefaultInstance[*MyService]()`.
- Trigger teardown explicitly in tests with `GetContainer().Shutdown()` when verifying `PreDestroy`/`Shutdown` hooks.

---

## 7. Development Workflow & Makefile Targets

This repository uses a self-documenting `Makefile` (`.DEFAULT_GOAL := help`, `.NOTPARALLEL:`) that separates
**mutating pre-commit tasks**, **read-only quality gates**, and **non-gating informative tasks**. Run `make` or
`make help` to view the live target list.

### Toolchain Prerequisites

- **Go 1.27+** (required by `go.mod`, including `go fix -diff`; `CGO_ENABLED=1` and a C toolchain are required for the
  default `--race` detector in `make test`)
- **`golangci-lint` v2** (configured by `.golangci.yml` `version: "2"` with both linters and the `gofmt`, `gofumpt`,
  and `goimports` formatters)
- **`ginkgo` v2** (resolved automatically from `go.mod` via `go run github.com/onsi/ginkgo/v2/ginkgo`; no global
  install required, or override with `GINKGO=ginkgo`)

Tool binaries, Ginkgo test flags, vulnerability scanner version/command, and the coverage output filename can be
overridden via Make variables (`GO`, `GOLANGCI_LINT`, `GINKGO`, `GINKGO_FLAGS`, `GOVULNCHECK_VERSION`, `GOVULNCHECK`,
`COVERPROFILE`). Release preflight targets also accept `RELEASE_NO_FETCH=1` and `SKIP_VULNCHECK=1`; `make prepare-release`
accepts `RELEASE_BRANCH`, `DROP_NEXT_RELEASES=1`, `RUN_CHECKS=1`, and `RELEASE_NO_FETCH=1`.

### Target Categories

#### Pre-commit (Mutating)

These targets **modify files** to prepare changes before committing and are never invoked implicitly by read-only
checks:

| Target | Command / Dependencies | Purpose |
| :--- | :--- | :--- |
| `make fix` | `go fix ./...` | Apply Go automated code fixes and modernizers (`cmd/fix`) |
| `make fmt` | `golangci-lint fmt ./...` | Format Go files using `.golangci.yml` formatters (`gofmt`, `gofumpt`, `goimports`) |
| `make tidy` | `go mod tidy` | Tidy `go.mod` and `go.sum` (opt-in; not run automatically by `pre-commit`) |
| `make pre-commit` | `fix` → `fmt` | Run source-mutating pre-commit tasks in order (`fix` runs before `fmt` so rewrites are formatted) |

#### Quality Gates (Read-Only — May Reject Code)

These targets **never modify tracked source files** and exit non-zero on failure, making them safe for CI, pre-push
verification, and strict checks:

| Target | Command / Dependencies | Purpose |
| :--- | :--- | :--- |
| `make vet` | `go vet ./...` | Run Go static analysis |
| `make fmt-check` | `golangci-lint fmt --diff ./...` | Fail if any file diverges from `.golangci.yml` formatting |
| `make fix-check` | `go fix -diff ./...` | Fail if any `go fix` modernization is pending |
| `make mod-check` | `GOWORK=off go mod verify` + `go mod tidy -diff` | Verify module checksums and `go.mod`/`go.sum` tidiness without modifying files |
| `make lint` | `golangci-lint run ./...` | Run all linters configured in `.golangci.yml` |
| `make test` | `$(GINKGO) run $(GINKGO_FLAGS) --coverprofile=$(COVERPROFILE) ./...` + exact coverprofile statement check | Run Ginkgo test suites (using the `go.mod` version) with race detection (`--race --covermode=atomic` by default) and coverage (writes gitignored `coverprofile.out`; fails if any statement in `coverprofile.out` is uncovered, avoiding `%.1f%%` rounding) |
| `make build-check` | `CGO_ENABLED=0` builds (`linux`/`darwin`/`windows`), no-CGO container tests, and `-tags=benchmark` compile check | Catch Windows/macOS/no-CGO build breakage, verify `ConditionalOnNoCGO` tests, and prevent benchmark bit-rot |
| `make vulncheck` | `GOWORK=off $(GOVULNCHECK) ./...` | Scan for reachable CVEs via `govulncheck` (requires network; pinned to `GOVULNCHECK_VERSION`, default `v1.11.0`, via `go run`) |
| `make check` | `vet` → `fmt-check` → `fix-check` → `mod-check` → `lint` → `test` | Complete offline read-only CI / code-rejection gate |

#### Release Preflight (Read-Only)

Backed by `scripts/release-preflight.sh` (sharing read-only Git/`go.mod` helpers in `scripts/release-lib.sh`, running
with `export GOWORK=off` so every gate evaluates the standalone `go.mod` module graph); never mutates tracked files,
`go.mod`, or Git history. These are local maintainer preflights—they re-verify `HEAD`, clean tree, and live remote tips
at completion (unless `RELEASE_NO_FETCH=1` is set, which skips both the initial fetch and live tip re-checks and labels
the pass as cached-refs only), but are not enforced automatically by `release-please` on GitHub. `make prerelease` also
requires a non-shallow clone (`git fetch --unshallow`):

| Target | Command / Dependencies | Purpose |
| :--- | :--- | :--- |
| `make prerelease` | `scripts/release-preflight.sh prerelease` | Preflight before cutting an RC on `next`: enforces clean `next` == `origin/next`, verifies all non-release `origin/main` commits (`git cherry` + `-x` trailers, including octopus merges) are synced and that `require` versions present in both `origin/main` and `next` have not regressed across root and `pkg/**/go.mod` (skipping `docs/go.mod` and `testdata/`), runs `check`, `build-check`, and `vulncheck`, and reports `deps-outdated` + commits since the last root release tag |
| `make release` | `scripts/release-preflight.sh release` | Preflight before cutting a stable release on `main`: enforces clean `main` == `origin/main`, checks root and `pkg/**/go.mod` (skipping `docs/go.mod` and `testdata/`) for disallowed development entries — SemVer prereleases in direct/indirect `require` directives, direct pseudo-versions (indirect pure Go pseudo-versions such as `v0.0.0-YYYYMMDDHHMMSS-<hash>` are allowed), and local-path or prerelease/pseudo-version `replace` directives — failing unless an entry (`require` or `replace`) carries the exact trailing comment `// x-release-please-version`, runs `check`, `build-check`, and `vulncheck`, and prints `deps-outdated`, a `main` ↔ `next` sync summary, and commits since the last root release tag |

#### Release Promotion (Mutating)

Backed by `scripts/prepare-release.sh` (sharing read-only audit helpers in `scripts/release-lib.sh`, running with
`export GOWORK=off`); creates and rebases a new local promotion branch without modifying `main`, `next`, or pushing to
`origin`:

| Target | Command / Dependencies | Purpose |
| :--- | :--- | :--- |
| `make prepare-release` | `scripts/prepare-release.sh` | Prepare a linear promotion branch from `origin/next` rebased onto `origin/main`: verifies clean tree, non-shallow history, local/remote parity for `main` and `next`, full `origin/main` → `origin/next` sync, and clean `go.mod` (no regressions vs. `origin/main`, no disallowed dev versions/local replaces); creates `RELEASE_BRANCH` (auto-derived as `release/vX.Y.Z` from `.release-please-next-manifest.json` when prerelease, else `release/prepare-main`) from `origin/next`, rebases linearly onto `origin/main` with `--no-update-refs` (keeping `chore(next): release ...` commits by default, or dropping them with `DROP_NEXT_RELEASES=1`), verifies tree equivalence against `origin/next` (allowing only `main`-release paths and, when dropping, `.release-please-next-manifest.json`), optionally runs `check` + `build-check` with `RUN_CHECKS=1`, and prints fast-forward/push/`make release` next steps |

#### Informative (Non-Gating)

Diagnostic and reporting targets excluded from `pre-commit`, `check`, and `validate`:

| Target | Command / Dependencies | Purpose |
| :--- | :--- | :--- |
| `make benchmark` | `$(GINKGO) run -v --tags=benchmark --label-filter=benchmark ./...` | Run opt-in Ginkgo/`gmeasure` benchmarks (`//go:build benchmark` + `Label("benchmark")`) |
| `make coverage` | `go tool cover -func=$(COVERPROFILE)` (auto-regenerates via Ginkgo if missing or older than `.go`/`go.mod`/`go.sum`) | Print per-function and total statement coverage (non-gating, works even below 100%; run `make clean && make coverage` to force a fresh audit after non-Go fixture changes) |
| `make deps-outdated` | `GOWORK=off go list -m -u` (direct deps) | List direct `go.mod` dependencies with newer versions available |

#### General & Workflow

| Target | Command / Dependencies | Purpose |
| :--- | :--- | :--- |
| `make` / `make help` | Built-in `awk` help printer | Display categorized targets and descriptions |
| `make all` | `check` | Alias for the full read-only verification suite |
| `make validate` | `pre-commit` → `vet` → `mod-check` → `lint` → silent `test` | Combined local/agent workflow: apply fixes & formatting, then run `vet`, `mod-check`, `lint`, and silent `test` (skipping redundant `fmt-check`/`fix-check` already applied by `pre-commit`; prints Ginkgo output only if tests fail or any statement is uncovered) |
| `make clean` | `rm -f -- $(COVERPROFILE) coverage.txt` | Remove generated coverage artifacts |

### Dual-Branch & Release Workflow (`main` / `next`)

- **`main`** holds stable releases (`vX.Y.Z`), Dependabot dependency updates, and hotfixes.
- **`next`** holds pre-releases (`vX.Y.Z-rc.N`), feature development, and breaking changes.
- **Syncing `main` → `next`**: Always cherry-pick hotfixes and Dependabot commits from `main` onto `next` with
  `git cherry-pick -x <sha>` (never rebase `next` across published `vX.Y.Z-rc.N` tags). The `-x` trailer allows
  `make prerelease` to recognize synced commits even after `go.mod`/`go.sum` conflict resolution.
- **Promoting `next` → `main`**: Run `make prepare-release` (from `next` or any clean branch) to create a local
  promotion branch (`release/vX.Y.Z` by default) from `origin/next` rebased linearly onto `origin/main`. By default,
  `chore(next): release ...` commits are kept so `.release-please-next-manifest.json` and `git cherry main next` stay
  aligned (`release-please` on `main` hides `chore` from `CHANGELOG.md` and keeps `vX.Y.Z-rc.N` tags on `next`); pass
  `DROP_NEXT_RELEASES=1` if you ever want to omit them. Review and verify (`make check && make build-check`, or pass
  `RUN_CHECKS=1`), then fast-forward local `main` (`git checkout main && git merge --ff-only <branch> && git push origin main`),
  run `make release` before merging the `release-please` PR on GitHub, and delete the temporary promotion branch.
- **Before releasing**: Run `make prerelease` on `next` before cutting an RC, and `make release` on `main` before
  merging a stable `release-please` PR.

### Recommended Agent Workflow

1. **Iterate with focused, read-only checks**: During development, run targeted package tests (e.g.,
   `go run github.com/onsi/ginkgo/v2/ginkgo run ./pkg/util`) or individual gates (`make test`, `make lint`,
   `make vet`) so you do not mutate unrelated files mid-edit.
2. **Prepare and verify before finishing**: Run `make validate` (or `make pre-commit` followed by `make check`) before
   reporting completion or committing. Only run `make tidy` when dependencies were intentionally added or removed.
3. **Verify read-only CI parity**: Use `make check` when auditing an existing tree or verifying that no formatting or
   `go fix` drift remains without touching tracked files.
4. **Keep benchmarks and coverage opt-in**: Place benchmarks behind `//go:build benchmark` with `Label("benchmark")` so
   `make test` stays fast and deterministic; run `make benchmark` before/after performance changes and `make coverage`
   when auditing statement coverage (`make coverage` auto-refreshes when `.go`, `go.mod`, or `go.sum` files are newer
   than `coverprofile.out`; run `make clean && make coverage` to force a fresh audit after changing non-Go fixtures such
   as embedded YAML or `testdata/`).
5. **Respect linter rules**: Do not silence failures with blanket `//nolint` directives — `.golangci.yml` enforces
   `nolintlint` (`require-specific: true`, `require-explanation: true`), so any exception must name the exact linter and
   justify why.
6. **Clean up artifacts**: Run `make clean` if you want to remove generated coverage files (`coverprofile.out`,
   `coverage.txt`) after testing.
