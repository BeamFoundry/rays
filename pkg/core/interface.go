package core

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"reflect"
	"sync"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

// Beam represent a beam definition, which is what the "container" instantiates and injects.
//
// There is a default [Beam] struct implementation [DefaultBeam], which can be built using the [BeamBuilder] type
// and the [NewBeamBuilder] function.
//
// There is no need to have your own implementation, but it's open.
type Beam interface {
	// Attributes() returns a map of string/string containing this beam attributes.
	//
	// Attributes are a way to mark Beam with values like "Qualifier" or "Primary".
	Attributes() map[string]string

	// Type() returns the struct type (as a pointer)
	Type() reflect.Type

	// AnnotatedType() may returns a different type, to look for annotations.
	//
	// This is mainly used by [Configuration] structs where each function may have as first argument an anonymous
	// struct defining other annotations than the parent [Configuration] struct.
	AnnotatedType() reflect.Type

	// Scope() represent the [BeamScope] (Singleton or Prototype)
	Scope() BeamScope

	// Foundry() represent the function used to create another instance of this [Beam].
	//
	// Implementation for a Singleton Beam should always return the same pointer to the struct, regardless of [context.Context].
	//
	// Implementations for a Prototype Beam will get from [context.Context] the following key/values :
	//
	//  - [PrototypeContextParentType] : [reflect.Type] of the parent object it is inject to.
	//
	//  - [PrototypeContextParentInstance] : (any) current instance of the parent object.
	//
	// NOTE: Default Foundry created by [BeamBuilder] do not care about those.
	// Only [Configuration] method [Beam] will receive them, if it has a [context.Context] argument.
	// Typical stereotyped Beam should use [BeamPrototypeWithContext.WithContext].
	Foundry() func(context.Context) (any, Error)
}

// BeamAttribute represents a base marker interface for a [Beam] attribute. Like for example [Qualifier].
//
// Those attributes may be used with an @:"Inject" tag to limit injection on a specific [Beam].
type BeamAttribute interface {
	_BeamAttribute()
}

// BeamAttributeEvaluator represents the interface a struct must implements to define an evaluator of a particular
// [BeamAttribute].
//
// That struct must contain that [BeamAttribute] marker interface. For example the [Primary] [BeamAttribute]
// and its [BeamAttributeEvaluator]:
//
//	type Primary interface {
//		BeamAttribute // Implements BeamAttribute
//		_Primary() // Marker interface method
//	}
//
//	type PrimaryEvaluator struct {
//		Primary
//	}
//
//	func (this *PrimaryEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
//		return "primary", nil
//	}
type BeamAttributeEvaluator interface {
	// EvaluateBeamAttribute() must return a value for that specific attribute, mostly taken from a struct tag.
	//
	// Returning a non-nil [Error] aborts Beam building (e.g., on invalid struct tags).
	// Returning an empty string with a nil error indicates that Beam does not have that attribute.
	EvaluateBeamAttribute(beam Beam) (string, Error)
}

// DerivedBeamAttributeEvaluator is an optional extension of [BeamAttributeEvaluator] for
// [BeamAttribute] marker interfaces derived from a single parent [BeamAttribute] via interface
// composition (for example, a FiberServer interface embedding [Server]).
//
// Each derived [BeamAttribute] interface must declare its own unexported marker method
// (e.g., _FiberServer()) so it is a strict subtype of its parent. Wrapper interfaces without
// a registered evaluator are not evaluated (use a Go type alias such as `type Alias = Server`
// if an alias is desired).
//
// During [BeamBuilder.Build], [BeamAttributeEvaluator.EvaluateBeamAttribute] runs first to
// compute the derived attribute's own value (if non-empty). Then EvaluateParentBeamAttribute
// runs to compute the value for its unique direct parent [BeamAttribute] among attributes with
// a registered [BeamAttributeEvaluator] (intermediate interfaces without an evaluator are
// transparent), continuing upward while each parent's evaluator also implements
// DerivedBeamAttributeEvaluator.
type DerivedBeamAttributeEvaluator interface {
	BeamAttributeEvaluator

	// EvaluateParentBeamAttribute() returns the non-empty attribute value to register for this
	// evaluator's unique direct parent [BeamAttribute] (resolved among [BeamAttribute] types
	// with a registered [BeamAttributeEvaluator]).
	//
	// Returning a non-nil [Error] or an empty string aborts [BeamBuilder.Build] with an [Error].
	EvaluateParentBeamAttribute(beam Beam) (string, Error)
}

// BeamConditional represents a base marker interface for a [Beam] conditional creation, like for example [ConditionalOnProfile]
type BeamConditional interface {
	_BeamConditional()
}

// BeamConditionEvaluator represents the interface a struct must implements to define an evaluator of
// a particular [BeamConditional].
//
// That struct must contain that [BeamConditional] marker interface.
type BeamConditionEvaluator interface {
	// EvaluateBeamCondition() must return true if a [Beam] satisfies that condition,
	// or a non-nil [Error] if condition metadata cannot be parsed.
	EvaluateBeamCondition(beam Beam, container InitializingContext) (bool, Error)
}

// FieldBeamConditionEvaluator is an optional extension of [BeamConditionEvaluator] that evaluates
// a [BeamConditional] directly from its [reflect.StructField] (including struct tags).
//
// Implementing this interface allows an evaluator to handle repeated, blank-named, or grouped
// conditions (such as inside [ConditionalOnAll] or [ConditionalOnAny]) directly while receiving
// the original [Beam] instance unmodified. Evaluators that compare [Beam] identity (for example,
// against [InitializingContext.FindBeams]) or inspect raw [reflect.StructField] metadata rather
// than using [DefaultTypeCache] must implement this interface.
type FieldBeamConditionEvaluator interface {
	BeamConditionEvaluator

	// EvaluateFieldCondition() evaluates the condition represented by field on beam.
	EvaluateFieldCondition(beam Beam, field *reflect.StructField, container InitializingContext) (bool, Error)
}

// BeamPostConstruct represents an interface with a PostConstruct function for a [Beam].
type BeamPostConstruct interface {
	// PostConstruct() is the function a Stereotyped struct can implement and the
	// container will call it once the Beam has been injected and any [BeamPrototypeWithContext]
	// (for Prototype Beams) and [InnerBeamPostConstruct] hooks have run.
	//
	// If an Error is returned, the initialization will fail.
	PostConstruct() Error
}

// BeamPrototypeWithContext represents an interface with a WithContext function for a Prototype [Beam].
//
// When defined on a Prototype [Beam], this function will be called first after injection,
// before any [InnerBeamPostConstruct.PostConstruct] and [BeamPostConstruct.PostConstruct].
type BeamPrototypeWithContext interface {
	// WithContext() is the function a Stereotyped Prototype struct can implement and the
	// container will call it once the [Beam] has been injected successfully.
	//
	// If an Error is returned, the initialization will fail.
	//
	// The [context.Context] will contain at least the following key/values :
	//
	//  - [PrototypeContextParentType] : [reflect.Type] of the parent object it is inject to.
	//
	//  - [PrototypeContextParentInstance] : (any) current instance of the parent object.
	//
	// Users can also populate the context with predefined key/values when used with a [Foundry].
	WithContext(context.Context) Error
}

// InnerBeamPostConstruct represents an interface with a PostConstruct function for a Composite struct.
type InnerBeamPostConstruct interface {
	// Stereotyped (parent) struct can also contain embedded (composite) struct with their own injected types.
	//
	// Those inner structs will be initialized with a pointer to their parent struct using this function,
	// after [BeamPrototypeWithContext.WithContext] (for Prototype Beams) and before [BeamPostConstruct.PostConstruct].
	PostConstruct(parent any) Error
}

// BeamRunner defines an interface [Application] Beams may implement to have it called by the container function Run() after Initialize().
//
// Because BeamRunner embeds [Application], only Beams embedding [Application] (or a [Stereotype] derived from it)
// qualify as BeamRunners and will be invoked by [ContainerConfiguration.Run].
//
// For [Configuration] factory methods, the Beam is registered under the method's declared return type, so the
// declared return type itself must satisfy BeamRunner (for example, BeamRunner, an interface embedding [Application]
// and Run(*sync.WaitGroup), or a concrete struct pointer embedding [Application]); returning a qualifying concrete
// value behind a narrower interface that does not embed [Application] will not register it as a BeamRunner.
type BeamRunner interface {
	Application
	// The container will first need to be [ContainerConfiguration.Initialize] without errors and when
	// [ContainerConfiguration.Run] is called, this function will be called.
	Run(wg *sync.WaitGroup)
}

// BeamPreDestroy represents an interface with a PreDestroy function for a [Beam].
//
// PreDestroy is called during container teardown when [ContainerConfiguration.Run] exits
// (or when Shutdown is invoked in tests), allowing singleton Beams to release resources and flush pending work.
type BeamPreDestroy interface {
	// PreDestroy() is called during container teardown to release resources held by the Beam.
	PreDestroy() Error
}

// BeamShutdown represents an interface with a Shutdown function for a [Beam].
//
// Shutdown is called during container teardown after [BeamPreDestroy.PreDestroy] has run
// on all initialized singleton Beams.
type BeamShutdown interface {
	// Shutdown() is called during container teardown after PreDestroy hooks have completed.
	Shutdown() Error
}

// BeamProvider is an interface representing a compile-in type which can provide Beams using a predefined stereotype.
//
// There is four main [Stereotype] : [Service], [Component], [Repository] and [Controller].
//
// There is two predefined [Stereotype] derived from [Component] : [Configuration] and [ConfigurationProperties].
//
// Those two marker interfaces are used by a struct implements [BeamProvider] and those stereotypes to have specialized [Beam].
type BeamProvider interface {
	ProvideBeam(reflect.Type, InitializingContext) (Beam, []Beam, Error)
	// ParentBeam must return a [Beam] for the struct implementing that Stereotype.
	//
	// For example for [ConfigurationProperties], this function create a [Beam] with a specific foundry,
	// which call [InitializingContext.ConfigUnmarshall] on that object.
	// ParentBeam(reflect.Type, InitializingContext) Beam
	// AdditionalBeams may return additional [Beam] to be registered.
	//
	// For example for [Configuration], this function returns all the [Beam] defined by struct functions.
	// AdditionalBeams(Beam, InitializingContext) []Beam
}

// ConfigurationParser represent the interface an object parsing a filesystems for configuration files need to implement.
type ConfigurationParser interface {
	ParseConfigurationFilesystem(fsys fs.FS, loader func(m map[string]any, profile string)) Error
}

// KeyValueConfigurationParser represents the interface an object parsing a filesystem for flat
// key-value configuration files (such as Java .properties) needs to implement.
type KeyValueConfigurationParser interface {
	ParseKeyValueFilesystem(fsys fs.FS, loader func(entries []KeyValueEntry[string, string], profile string) Error) Error
}

// InitializingContext represent a limited set of container functions avaiiable during a container initializing.
// Mainly used by [BeamProvider] implementations.
type InitializingContext interface {
	// Add [ContainerContext] methods
	Environment

	// FindBeams() find all the beams with a defined reflect.Type
	FindBeams(reflect.Type) []Beam

	// FindBeamsByAttributes() find all the beams by attributes, like "Qualifier" or "Primary".
	FindBeamsByAttributes(reflect.Type, map[string]string) []Beam

	// GetInstance() let you get a [Beam] created , injected and initialized instance.
	//
	// Mostly used inside [BeamProvider] to retrieve a parent Beam instance to call methods on it,
	// letting you create child [Beam].
	GetInstance(beam Beam) any
	// GetMethodAnnotedType() will analyze a reflect.Method to check for an anonymous struct in its first argument,
	// and return a reflect.Type (always of a struct pointer), and a reflect.Value (either struct or pointer of struct).
	//
	// The [reflect.Value] can be used directly as a [Beam.AnnotatedType], while the [reflect.Value] can be used as-is
	// as an argument to [reflect.Method.Call].
	//
	// This [reflect.Value] will not have it's field injected. To do that you have to call
	// [InitializingContext.InjectMethodAnnotedValue], from a the Beam foundry function.
	//
	// Mainly used by [BeamProvider] implementing struct.
	GetMethodAnnotedType(method *reflect.Method) (reflect.Type, reflect.Value)

	// InjectMethodAnnotedValue() will inject fields on a [reflect.Value].
	// For this to work, it should be done from the Beam foundry method.
	//
	// Mainly used by [BeamProvider] implementing struct.
	InjectMethodAnnotedValue(value reflect.Value, parent any) Error
}

// Environment let you access the container parameters, once the container is initialized.
//
// This interface may be injected.
type Environment interface {
	// ActiveProfiles() returns the list of active profiles
	ActiveProfiles() []string

	// ConfigValue() retrieve a single configuration value as a string, bool indicates if the value was found.
	ConfigValue(path string) (string, bool)

	// ConfigUnmarshall()
	ConfigUnmarshall(path string, object any) Error

	// LoggerForClass() returns a [Logging] configured for the package or type of class.
	LoggerForClass(class any) Logging

	// LoggerForType() returns a [Logging] configured for the given [reflect.Type].
	LoggerForType(rtype reflect.Type) Logging

	// LoggerForPackage() returns a live [Logging] associated with the given Go package path.
	LoggerForPackage(pkg string) Logging
}

// ContainerConfiguration represent the interface exposed by the container to configure and initialize it.
//
// It's mainly used from the [rays.ApplicationContext] function.
//
// From a main() application function it will :
//
//   - Lets you specify what profiles need to be activated
//
//   - Add [fs.FS] to be parsed
//
//   - Declare an override of a configuration key.
//
//   - Enable scanning (disabled by default)
//
//   - Set you own logging handler
//
//   - Initialize the container engine
//
//   - Finally Run all [BeamRunner].
//
// For a module developper it will let you define default configurations (not be erased after a test is runned).
type ContainerConfiguration interface {
	// Logger() lets you retrieve thez default Logging. Useful from main().
	Logger() Logging

	// LoggerForPackage() returns a live [Logging] associated with the given Go package path.
	// Safe to call before [ContainerConfiguration.Initialize] (e.g. from init()); its handler,
	// output, and level are automatically synchronized when the container boots or resets.
	LoggerForPackage(pkg string) Logging

	// SetLoggingHandler() lets define a different log handler, override the current log mecanism.
	// The factory replaces the active handler; do not wrap a previously captured Logger().Handler()
	// (which is a live proxy). Use [ContainerConfiguration.WrapLoggingHandler] to decorate handlers.
	SetLoggingHandler(handler func(io.Writer, *slog.HandlerOptions) slog.Handler)

	// WrapLoggingHandler() registers a wrapper function to decorate the active [slog.Handler].
	// Wrappers are applied in registration order around the configured logging handler,
	// including any loggers already cloned for specific packages or types.
	WrapLoggingHandler(wrapper func(slog.Handler) slog.Handler)

	// SetActiveProfiles() set the list of active profiles
	SetActiveProfiles([]string) Error

	// AddOverride() will defined a configuration to override, useful for command-line defined overrides or environment variables.
	AddOverride(key, value string) Error

	// AddConfigFS() will add a FS to scan for configuration
	AddConfigFS(fs.FS) Error

	// AddDefaultConfigFS() loads default config in the provided FS.
	AddDefaultConfigFS(fs.FS) Error
	//
	// NOTE: Those will not be erased on container resets in testing.

	// LoadDefaultConfig() loads default config.
	//
	// NOTE: Those will not be erased on container resets in testing.
	//
	// WARNING: You should not deep down any map type other that map[string]any.
	LoadDefaultConfig(map[string]any) Error

	// LoadDefaultConfigAt() loads default config at a given hierarchy.
	//
	// WARNING: You should not deep down any map type other that map[string]any.
	LoadDefaultConfigAt(map[string]any, string) Error
	//
	// NOTE: Those will not be erased on container resets in testing.

	// CopyDefaultConfig() lets you duplicate a "default" configuration key.
	CopyDefaultConfig(from, to string) Error

	// CopyDefaultConfigForProfile() lets you duplicate a "default" configuration key for a profile only.
	CopyDefaultConfigForProfile(from, to, profile string) Error

	// Initialize() will initialize the container.
	Initialize() Error

	// Run will call all the [BeamRunner] ([Application]) Beams.
	Run()
}

// TransactionProvider represents a non-generic transaction provider managed by [TransactionManager].
type TransactionProvider interface {
	// Start begins a transaction on the underlying resource for the current goroutine.
	Start() Error

	// Commit commits the active transaction on the underlying resource for the current goroutine.
	Commit() Error

	// Rollback rolls back the active transaction on the underlying resource for the current goroutine.
	Rollback() Error

	// End cleans up and releases any goroutine-local transaction state on the underlying resource.
	End()

	// SetError reports an error from a repository or resource to the provider and [TransactionManager],
	// triggering an immediate rollback across all participating providers on the current goroutine.
	SetError(err Error)

	// Error returns any error recorded on the current goroutine's transaction.
	Error() Error
}

// Transactional represent a transaction provider for a <T> type.
type Transactional[T any] interface {
	TransactionProvider

	// Get returns the active transactional resource <*T> for the current goroutine,
	// lazily enlisting in the current [TransactionManager] transaction if one is active.
	Get() *T
}

// TransactionManager coordinates goroutine-local [context.Context] and transaction state
// across multiple [TransactionProvider] ([Transactional]) implementations.
type TransactionManager interface {
	Manager

	// SetContext binds ctx to the current goroutine (defaults to [context.Background] if nil).
	SetContext(ctx context.Context)

	// GetContext returns the [context.Context] bound to the current goroutine,
	// or [context.Background] if none is set.
	GetContext() context.Context

	// ClearContext resets the [context.Context] for the current goroutine back to default.
	ClearContext()

	// Enlist registers a [TransactionProvider] in the current goroutine's active transaction
	// and starts its underlying transaction if not already enlisted.
	Enlist(provider TransactionProvider) Error

	// BeforeCommit registers a callback to execute on the current goroutine during [TransactionManager.Commit],
	// strictly before any enlisted [TransactionProvider] instances commit.
	// Callbacks run in FIFO registration order while the transaction is still active, allowing provider
	// enlistment and additional hook registrations. Returning an [Error] or panicking aborts the commit
	// and triggers rollback.
	BeforeCommit(fn func() Error) Error

	// AfterCommit registers a callback to execute on the current goroutine during [TransactionManager.End],
	// strictly after all enlisted [TransactionProvider] instances have committed and ended and goroutine-local
	// transaction state has been cleared (in [TransactionManager.Transactional], this runs before returning).
	// Callbacks run in FIFO registration order with [TransactionManager.GetContext] preserved and
	// [TransactionManager.IsActive] returning false. Registered callbacks are discarded on failure or rollback.
	AfterCommit(fn func() Error) Error

	// AfterRollback registers a callback to execute on the current goroutine during [TransactionManager.End],
	// strictly after an unsuccessful transaction has finalized, all enlisted [TransactionProvider] instances have
	// ended, and goroutine-local transaction state has been cleared (in [TransactionManager.Transactional], this
	// runs before returning). Callbacks run in LIFO (reverse registration) order with [TransactionManager.GetContext]
	// preserved and [TransactionManager.IsActive] returning false whenever a transaction ends without committing.
	// Rollback is best-effort and earlier providers may remain committed if a later provider's Commit fails.
	AfterRollback(fn func() Error) Error

	// Start begins a new coordinated transaction on the current goroutine.
	Start() Error

	// IsActive returns true if a transaction is currently active on the current goroutine.
	IsActive() bool

	// Commit commits all enlisted [TransactionProvider] instances on the current goroutine.
	Commit() Error

	// Rollback rolls back all enlisted [TransactionProvider] instances on the current goroutine.
	Rollback() Error

	// End finalizes and cleans up the active transaction and all enlisted [TransactionProvider]
	// instances on the current goroutine.
	End()

	// Transactional executes action inside a coordinated transaction on the current goroutine,
	// committing on success or rolling back if action returns an [Error], panics, or any
	// participating provider reports an error via [TransactionManager.SetError].
	Transactional(action func() Error) Error

	// SetError records an [Error] on the current goroutine's active transaction and immediately
	// triggers [TransactionProvider.Rollback] on all enlisted providers.
	SetError(err Error)

	// Error returns the [Error] recorded on the current goroutine's active transaction, or nil.
	Error() Error
}

// Manager is a marker interface to differentiate a provider of a component type and
// a manager which proxy for many component of that type.
type Manager interface {
	_Manager()
}
