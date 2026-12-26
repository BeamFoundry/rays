---
title: "Declarative Annotations & Tag Binding"
weight: 6
---

# Declarative Annotations & Tag Binding

Rays provides a unified struct-tag parsing, configuration placeholder interpolation, and struct-binding engine on `core.DefaultTypeCache` (`pkg/core`). It powers built-in qualifiers, conditionals, and `@:"Inject"` tags—and lets extension modules (such as `rays-cache` or `rays-messaging`) and application code define their own Java-like declarative annotations on structs and struct members without writing custom reflection parsers.

## 1. Configuration Placeholders (`${path}` and `${path:default}`)

Any annotation tag parsed through `DefaultTypeCache` (including `Qualifier`, `Server`, `ConditionalOnProfile`, `ConditionalOnProperty`, `@:"Inject,Qualifier{...}"`, `TypeCache.Parse*`, `BindAnnotation*`, and `BindMember`) automatically resolves `${path}` and `${path:default}` placeholders against the active `BootLoader` configuration (including profile overrides and `AddOverride` values):

```go
type StorageConfig struct {
    Configuration
}

func (c *StorageConfig) PrimaryStorage(
    _ struct {
        Qualifier `Name:"${app.storage.primary:aws}"`
    },
) *Storage {
    return NewStorage("primary")
}

type StorageConsumer struct {
    Service
    // Resolves from YAML/overrides, or falls back to "aws"
    store *Storage `@:"Inject,Qualifier{${app.storage.selected:aws}}"`
}
```

### Placeholder Rules

- **Strict syntax**: Only `${path}` and `${path:default}` are supported.
- **Inline interpolation**: Placeholders can be embedded inside larger strings (e.g. `"cache-${app.env:dev}"`).
- **Colons in defaults & bracketed keys**: The first `:` outside `[...]` splits the path from the default, so defaults like `${app.cache.l2:redis:primary}` and bracketed keys like `${[a:b].c:fallback}` work seamlessly.
- **Missing keys**: Referencing `${missing.key}` without a `:default` returns an `AnnotationTagError`.
- **Safe diagnostics**: When type conversion fails on a dynamically resolved value (via `${...}` or a custom `TagValueResolver`), Rays omits the resolved value and value-bearing parser cause from the `AnnotationTagError` attributes, logging only the unexpanded tag expression and target type.

---

## 2. Struct-Level Annotation Binding (`BindAnnotation*`)

Custom struct-level marker interfaces do **not** need to embed `BeamAttribute`—any marker interface with a private marker method works:

```go
type Cacheable interface {
    _Cacheable()
}

type CacheableSpec struct {
    Name      string        `validate:"required"`
    L2        string        `config:"l2"`
    TTL       time.Duration `validate:"gt=0"`
    CloneMode CloneMode
    TxAware   bool
}
```

Users can declare the marker on their Beam using **direct Go struct tags**, **`@` shorthand**, or **direct YAML config object binding** (combinable with inline or direct tag overrides):

```go
// 1. Direct struct tags (Java-like class annotation)
type UserRepository struct {
    Repository
    Cacheable `Name:"users" TTL:"5m" L2:"redis:primary" TxAware:"true" CloneMode:"AUTO"`
}

// 2. `@` shorthand (bare bool keys mean true)
type OrderRepository struct {
    Repository
    Cacheable `@:"Name=orders,TTL=2m,TxAware"`
}

// 3. Direct config object binding with inline or direct tag overrides
type ProductRepository struct {
    Repository
    Cacheable `@:"${app.cache.products}" L2:"${app.cache.l2:redis:fallback}"`
}
```

Bind the marker inside an `InnerBeamPostConstruct` hook or `BeamProvider`:

```go
spec := CacheableSpec{TTL: time.Minute} // Pre-populated defaults are preserved when omitted
present, err := DefaultTypeCache.BindAnnotation[Cacheable](reflect.TypeOf(parent), &spec)
```

- `DefaultTypeCache.BindAnnotation[A](reflectType, dst) (bool, Error)` — matches the exact embedded marker interface `A`.
- `DefaultTypeCache.BindAnnotationForInterface[I](reflectType, dst) (bool, Error)` — matches the first embedded marker interface implementing `I`.
- `DefaultTypeCache.BindField(field, dst) (bool, Error)` — binds directly from a `*reflect.StructField`.
- Passing `dst == nil` performs a **marker-only** presence check and returns `AnnotationTagError` if any struct tags are present on the embedded marker.
- Declaring the same property twice across `@` and direct tags returns `AnnotationTagError`.

---

## 3. Member-Level `@` Binding (`BindMember`)

Struct members group multiple declarative annotations inside a single `@` tag:

```go
type UserRepository struct {
    Repository
    Cacheable `@:"${app.cache.users}"`

    findByEmail  func(string) Optional[*User] `@:"Cache${app.cache.methods.findByEmail}{CacheNil}"`
    findByRole   func(string) []*User         `@:"Cache{TTL=${app.cache.roleTtl:30s},L1Only}"`
    liveCount    func() int64                 `@:"CacheSkip"`
    evictByEmail func(string) Error           `@:"CacheEvict{Key=findByEmail},CacheEvict{Key=findByRole}"`
    resetAll     func() Error                 `@:"CacheEvict{All=true}"`

    CacheRepositoryBase
}
```

Use `DefaultTypeCache.BindMember(field, name, dst) (present bool, err Error)` to inspect and bind member annotations:

| `dst` form | Behavior |
| :--- | :--- |
| `nil` | **Marker-only check** (e.g., `@:"CacheSkip"`). Errors if `{...}`, `${path}`, or duplicate occurrences are present. |
| `*S` | **Single struct binding**. Errors if `name` appears more than once on the field. |
| `*[]S` or `*[]*S` | **Repeated annotation binding**. Binds every occurrence of `name` on the field in declaration order. |

`BindMember` scans the `@` tag with `ParseAtTagRaw` first and validates entries (`ParseAtEntries`) only on annotations matching `name`, so unrelated annotations on the same field (such as opaque DI qualifiers like `@:"Inject,Qualifier{east,},CacheSkip"`) never interfere with one another.

### Quoting & Escaping Inside `@` Tags

- **Prefer single quotes in Go struct tags**: Wrap values containing commas, spaces, or braces in single quotes—for example, `` `@:"Cache{Tags='a,b,c',Note='hello,world'}"` ``.
- **Backslash escapes vs. Go struct-tag literals**: The decoded `@` tag parser (`ParseAtTag`, `ParseAtEntries`, `ParseStructAtTag`) recognizes single-backslash escapes (`\,`, `\}`, `\=`, `\\`, `\'`). However, Go's `reflect.StructTag.Lookup("@")` decodes the double-quoted `"..."` tag value with `strconv.Unquote` first, so writing a single `\,` inside a Go raw struct tag makes the tag invalid. When writing backslash escapes directly in Go source, double the backslash (e.g. `` `@:"Cache{Note=hello\\,world}"` ``) or use single quotes instead.

---

## 4. Target Struct Rules, Config Key Mapping, and Validation

### Exported Fields Only

Binding target structs must only contain **exported fields** (checked at the root struct and recursively through nested structs, pointers, slices, arrays, and maps). Nested leaf `encoding.TextUnmarshaler` fields (such as `time.Time` or `lang.Enum[T]`) are exempt so they can be used naturally as fields, while passing a `TextUnmarshaler` struct containing private fields directly as the root target is still rejected.

### Booleans, Aliases, and Defaults

- **Omitted keys**: Leave pre-populated values on `dst` untouched.
- **Unknown keys**: Return `AnnotationTagError`.
- **Boolean fields (`bool` / `*bool`)**: Bare presence (`CacheNil`, `L1Only`) or an empty direct struct tag (`TxAware:""`) sets the field to `true`; explicit `=false` sets `false`.
- **Aliases**: Add `` `alias:"Key,Name"` `` to accept alternate tag keys for a field.
- **Single-value shorthand**: Add `` `alias:"_"` `` on a field (or define a 1-field target struct) to support bare positional arguments like `@:"CacheEvict{findByEmail}"`.
- **Supported inline types**: `string`, all numeric types, `bool`, `[]byte`, `time.Duration`, `encoding.TextUnmarshaler` (including `lang.Enum[T]`), pointers to those types, and comma-separated slices.

### Direct Config Object Binding (`${config.path}`)

When an annotation references a configuration subtree—either on a struct marker (``Cacheable `@:"${app.cache.users}"` ``) or on a member annotation (`` `@:"Cache${app.cache.methods.findByEmail}{CacheNil}"` ``)—Rays:

1. Looks up the map subtree via `Config.GetMapSubConfig(path)` (returns an error if missing or not a map).
2. Unmarshals it into `dst` using exported-field key resolution (without running validation yet):
   1. `config:"..."` tag
   2. `private:"..."` tag
   3. Acronym-aware `lowerCamelCase` (`Name` → `name`, `TxAware` → `txAware`, `TTL` → `ttl`, `L1Only` → `l1Only`, `HTTPServer` → `httpServer`)
3. Applies any explicit `{...}` / inline / direct tag overrides on top of the loaded values.
4. Runs validation **once** after all overrides are applied.

### Automatic Localized Validation

After binding, `dst` is automatically validated using the active `BootLoader` `MessageSourceValidator` (`rays.locale` / `rays.localization`, configured with `validator.WithRequiredStructEnabled()` and `config` > `private` > `json`/`form`/`xml`/`field` > `lowerCamelCase` field-name reporting). When running outside a booted container, Rays falls back to a built-in English validator with the same options.

---

## 5. Complete Extension Module Example (`InnerBeamPostConstruct`)

Using `Cacheable` and `CacheableSpec` from Section 2 alongside the member target structs below:

```go
type CacheMethodSpec struct {
    TTL      time.Duration `validate:"gte=0"`
    CacheNil bool
    L1Only   bool
}

type CacheEvictSpec struct {
    Key string `alias:"_"`
    All bool
}

type CacheRepositoryBase struct {
    classSpec   CacheableSpec
    methodSpecs map[string]CacheMethodSpec
    skipped     map[string]bool
    evicts      map[string][]CacheEvictSpec
}

var _ InnerBeamPostConstruct = &CacheRepositoryBase{}

func (b *CacheRepositoryBase) PostConstruct(parent any) Error {
    rt := reflect.TypeOf(parent)
    spec := CacheableSpec{TTL: time.Minute}
    if _, err := DefaultTypeCache.BindAnnotation[Cacheable](rt, &spec); err != nil {
        return err
    }
    b.classSpec = spec
    b.methodSpecs = map[string]CacheMethodSpec{}
    b.skipped = map[string]bool{}
    b.evicts = map[string][]CacheEvictSpec{}

    for f := range rt.Elem().Fields() {
        if skip, err := DefaultTypeCache.BindMember(&f, "CacheSkip", nil); err != nil {
            return err
        } else if skip {
            b.skipped[f.Name] = true
        }

        var mSpec CacheMethodSpec
        if ok, err := DefaultTypeCache.BindMember(&f, "Cache", &mSpec); err != nil {
            return err
        } else if ok {
            b.methodSpecs[f.Name] = mSpec
        }

        var eSpecs []CacheEvictSpec
        if ok, err := DefaultTypeCache.BindMember(&f, "CacheEvict", &eSpecs); err != nil {
            return err
        } else if ok {
            b.evicts[f.Name] = eSpecs
        }
    }
    return nil
}
```

---

## 6. Isolated Unit Testing

When testing annotation binding in isolation without booting a full container, construct a dedicated `TypeCache` with custom options:

```go
tc := NewTypeCache(
    WithTagConfigProvider(myStubConfigProvider),
    WithTagStructValidator(myStubValidator),
)
present, err := tc.BindAnnotation[Cacheable](reflect.TypeFor[*UserRepository](), &spec)
```

For low-level parsing without struct binding, `pkg/core` also exports `ParseAtTag`, `ParseAtTagRaw`, `ParseAtEntries`, `ParseStructAtTag`, and `(*TypeCache).ResolveTagValue`.
