---
title: "Dependency Injection"
weight: 2
---

# Dependency Injection

Rays relies on struct tags to identify injection points.

## Basic Injection

Add `@:"Inject"` to any field that is a **pointer to a struct** or an **interface**.
The container will automatically find and wire the matching Beam by type.

**Note**: *You cannot inject into a concrete value type (like `db Database` instead of `db *Database`),
as this would break the singleton pattern by copying the struct by value.*

```go
import . "github.com/BeamFoundry/rays/pkg/core"

type OrderService struct {
    Service
    inventory *InventoryService `@:"Inject"`
    payment   PaymentGateway    `@:"Inject"` // Interfaces do not need a '*'
}
```

## Private Field Superiority
Idiomatic Go encourages hiding internal state. Rays uses reflection to inject into private fields,
meaning your dependencies aren't exposed to other packages.

## Qualifier & Primary (Resolving Ambiguity)

If you have multiple Beams of the same type, the container will panic with an ambiguity error.
Use `Qualifier` to differentiate them, and `Primary` to set a default fallback.

A default `Qualifier` is always defined for all beams. When using `Configuration`, the qualifier it
is taken from the method's name, uncapitialized. On it can be overwitten using the `Qualifier` interface
in an anonymous struct (a non-named type struct) as the first argument to the method.

```go
import . "github.com/BeamFoundry/rays/pkg/core"

type CloudConfig struct {
    Configuration
}

// Define identical types, marking one as Primary
func (c *CloudConfig) PrimaryStorage(
    _ struct {
        Primary
        Qualifier `Name:"aws"`
    },
) *Storage {
    return &Storage{provider: "AWS"}
}

func (c *CloudConfig) BackupStorage(
    _ struct {
        Qualifier `Name:"gcp"`
    },
) *Storage {
    return &Storage{provider: "GCP"}
}

// 1. Inject a specific one using the Qualifier tag syntax
type BackupService struct {
    Service
    store *Storage `@:"Inject,Qualifier{gcp}"`
}

// 2. Inject the primary one implicitly (no Qualifier needed)
type ImageService struct {
    Service
    store *Storage `@:"Inject"` // Automatically resolves to the PrimaryStorage (AWS)
}
```

### BeamAttributes

Other attributes can be defined and are easily extendable.

For example, the `Server` `BeamAttribute`, defined in the `core` package, with a corresponding
`BeamAttributeEvaluator` implementation (hidden in an internal package), lets you add another attribute
to injection tags:

```go
type Server interface {
	BeamAttribute
	_Server()
	_Name_Server() string
}

type ServerEvaluator struct {
	Server
}

// Ensure type is compiled in.
var _, _ = any(&ServerEvaluator{}).(BeamAttributeEvaluator)

// Ensure interface implementation.
var _ BeamAttributeEvaluator = &ServerEvaluator{}

// EvaluateBeamAttribute implements [BeamAttributeEvaluator].
func (q *ServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[Server](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", ""), nil
}
```

For example, you can wire on the `Server` attribute:

```go
import . "github.com/BeamFoundry/rays/pkg/core"

type CloudConfig struct {
    Configuration
}

func (c *CloudConfig) AwsStorage(
    _ struct {
        Primary
    },
) *Storage {
    return &Storage{provider: "AWS"}
}

func (c *CloudConfig) GcpStorage(
    _ struct {
        Server `Name:"gcp"`
    },
) *Storage {
    return &Storage{provider: "GCP"}
}

type BackupService struct {
    Service
    store *Storage `@:"Inject,Server{gcp}"`
}

type ImageService struct {
    Service
    store *Storage `@:"Inject"`
}
```

#### Deriving BeamAttributes (`DerivedBeamAttributeEvaluator`)

You can specialize an existing `BeamAttribute` using single-parent interface composition — for example,
deriving `FiberServer` from `Server` so Fiber-specific modules can group by `FiberServer` while
framework-agnostic modules (such as a shared security module) continue grouping by a namespaced `Server`
value without `"primary"` collisions across server stacks.

Declare a unique unexported marker method (e.g., `_FiberServer()`) on the derived interface, and
implement `DerivedBeamAttributeEvaluator` on its evaluator:

```go
type FiberServer interface {
	Server
	_FiberServer()
}

type FiberServerEvaluator struct {
	FiberServer
}

var _, _ = any(&FiberServerEvaluator{}).(DerivedBeamAttributeEvaluator)

func (e *FiberServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[FiberServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (e *FiberServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "rays.fiber." + beam.Attributes()["FiberServer"], nil
}
```

When a Beam embeds `FiberServer` (untagged or with `Name:"admin"`), `BeamBuilder.Build()` runs
`EvaluateBeamAttribute` first (registering `FiberServer="primary"` or `"admin"`), then runs
`EvaluateParentBeamAttribute` to register the direct parent attribute (`Server="rays.fiber.primary"` or
`"rays.fiber.admin"`):

- **Single-parent chaining**: The direct parent is resolved among `BeamAttribute` types that have a
  registered `BeamAttributeEvaluator` (intermediate interfaces without an evaluator are transparent).
  If that parent attribute's evaluator also implements `DerivedBeamAttributeEvaluator`, evaluation
  continues upward along the single-parent chain. Multi-parent (diamond) derived attributes fail with
  `AmbiguousParentBeamAttribute`, and a root attribute evaluator implementing
  `DerivedBeamAttributeEvaluator` fails with `InvalidDerivedBeamAttribute`.
- **Optional child, required parent**: `EvaluateBeamAttribute` may return `""` if you only want to
  register the specialized parent attribute. Returning `""` or an `Error` from
  `EvaluateParentBeamAttribute` aborts `BeamBuilder.Build()` (`EmptyParentBeamAttribute` on empty
  string) without defining any attributes. If you only want to register the child attribute, implement
  `BeamAttributeEvaluator` without `DerivedBeamAttributeEvaluator`.
- **No evaluator, no evaluation**: A derived or wrapper `BeamAttribute` without its own evaluator is
  skipped (no attribute is defined; use a Go type alias such as `type CustomServer = Server` if you
  only want an alias).
- **Conflict detection**: Embedding both a parent and derived attribute on the same Beam (e.g. `Server`
  and `FiberServer`), or two sibling derived attributes that write the same parent key (e.g.
  `FiberServer` and `EchoServer` both writing `"Server"`), fails `BeamBuilder.Build()` with
  `BeamAttributeConflict`.

## Optional Injection (`Optional[T]`)

By default, if you inject a dependency that does not exist, the container panics and stops booting.
If a dependency is truly optional, wrap it in `Optional[T]` (in the `lang` package).

```go
import (
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/lang"
)

type MetricsService struct {
    Service
    tracer Optional[*DatadogTracer] `@:"Inject"`
}

func (m *MetricsService) Report() {
    if m.tracer.IsPresent() {
        m.tracer.Get().Send(...)
    }
}
```

## Multi-Binding (Slices & Maps)

Advanced architectural patterns (like the Strategy Pattern) rely on injecting *multiple* implementations of an interface or struct. Rays natively supports multi-binding into slices and maps for both interface types and struct pointers.

### Slice Injection (`[]T`)

Injecting into a slice will populate it with all registered Beams that match the slice's underlying type.

### Map Injection (`map[string]T`)

Injecting into a map requires the key to be of type `string`. Rays will map the injected Beams by their Qualifier name. The key will be the injected Beam's `Qualifier` value.

```go
import . "github.com/BeamFoundry/rays/pkg/core"

type CommandHandler interface {
    HandleCommand()
}

type ServerNotification struct {
    Configuration
    Server `Name:"primary"`
}

func (s *ServerNotification) Email() CommandHandler {
    ...
}

func (s *ServerNotification) Sms() CommandHandler {
    ...
}

type NotificationDispatcher struct {
    Service

    // Injects all available handlers as a slice
    allHandlers []CommandHandler `@:"Inject"`

    // Injects handlers mapped by their qualifier name ("email", "sms")
    handlerMap map[string]CommandHandler `@:"Inject"`
}

func (d *NotificationDispatcher) Dispatch(handlerName string) {
    if handler, exists := d.handlerMap[handlerName]; exists {
        handler.HandleCommand()
    }
}
```

### Map Injection with custom grouping

Of course you can group on different attributes, an a default value can be specified from beams not having
the attribute defined.

```go
import . "github.com/BeamFoundry/rays/pkg/core"

type PrimaryServerNotification struct {
    Configuration
    Server `Name:"primary"`
}

func (p *PrimaryServerNotification) Email() CommandHandler {
    ...
}

func (p *PrimaryServerNotification) Sms() CommandHandler {
    ...
}

type SecondaryServerNotification struct {
    Configuration
}

func (s *SecondaryServerNotification) Log() CommandHandler {
    ...
}

type NotificationDispatcher struct {
    Service

    // Inject all handlers by Server attribute, defaulting to secondary
    handlers map[string][]CommandHandler `@:"Inject{GroupBy=Server,Default=secondary}"`
}

func (d *NotificationDispatcher) Dispatch (serverName string) {
  if handlers, exists := d.handlers[serverName]; exists {
    for _, handler := range handlers {
      handler.HandleCommand()
    }
  }
}
```

