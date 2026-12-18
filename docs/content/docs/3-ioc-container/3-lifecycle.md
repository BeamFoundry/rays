---
title: "Lifecycle Management"
weight: 3
---

# Lifecycle Management

Rays uses a strict, deterministic phase model to ensure application stability.

## Phase 1: Instantiation & Wiring
1. The container scans for all embedded stereotypes.
2. It calls `New()` on structs that implement it to set up initial state.
3. It maps `ConfigurationProperties` from YAML.
4. It resolves all `@:"Inject"` tags and assigns pointers (or interface references).

*Note: Because no business logic runs in Phase 1, Rays natively handles **Circular Dependencies** between singletons.*

## Phase 2: Initialization (`WithContext` & `PostConstruct`)

Once everything is wired, the container executes initialization hooks. This is where you bind request context, validate config, open connections, etc.

### Lifecycle Interfaces & Execution Order

Rays provides three initialization interfaces in `pkg/core`:

* **`BeamPrototypeWithContext`**: `WithContext(ctx context.Context) Error` — for `Prototype` Beams to receive the creation `context.Context` (including `PrototypeContextParentType` and `PrototypeContextParentInstance`).
* **`InnerBeamPostConstruct`**: `PostConstruct(parent any) Error` — for anonymous embedded structs. The container passes a pointer to the parent struct that embedded it, which is powerful for building generic base modules.
* **`BeamPostConstruct`**: `PostConstruct() Error` — for the Beam itself.

Depending on the Beam scope, hooks execute in a strict deterministic order:

* **Singleton Beams**:
  1. `InnerBeamPostConstruct.PostConstruct(parent any) Error` on any embedded structs.
  2. `BeamPostConstruct.PostConstruct() Error` on the Beam itself (if defined).
* **Prototype Beams** (run each time an instance is forged or injected):
  1. `BeamPrototypeWithContext.WithContext(ctx context.Context) Error` on the Beam (if defined).
  2. `InnerBeamPostConstruct.PostConstruct(parent any) Error` on any embedded structs (if defined).
  3. `BeamPostConstruct.PostConstruct() Error` on the Beam itself (if defined).

If any hook on a Beam instance returns an `Error`, initialization of that instance stops immediately and its remaining hooks are not called:

* **Singleton Beam `PostConstruct` (and embedded `InnerBeamPostConstruct`) failures** during `ctx.Initialize()` abort initialization immediately and return the hook error without running `BeamPreDestroy` or `BeamShutdown` teardown, so hooks should clean up any partial resources they acquired before returning an error.
* **Prototype Beam hook failures** abort direct single-field injection or `Foundry.Forge(ctx)` calls, whereas failures during `slice`, `map`, or `Optional[T]` injection are logged and the failed instance is omitted so `ctx.Initialize()` can still succeed.
* **`InnerBeamPostConstruct` failures on `InitializingTask` or `ScheduledTask` argument structs** cause task registration to return an error and `ctx.Initialize()` to call `Shutdown()`, allowing `BeamPreDestroy` and `BeamShutdown` hooks on already-initialized singletons to run.

### Standard Hooks vs Hierarchical Hooks

* **Parent Types** implement `PostConstruct() Error` (and optionally `WithContext(ctx context.Context) Error` for `Prototype` Beams).
* **Embedded Types** implement `PostConstruct(parent any) Error`.


Here is a complete example showing `New()`, embedded hooks, interface enforcement, and composition working together:

```go
import (
    "fmt"
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/lang"
)

// 1. Define a contract for parents embedding the BaseWorker
type Worker interface {
    WorkerName() string
}

// 2. Define the reusable Base Module
type BaseWorker struct {
    logger Logging `@:"Inject"`
    worker Worker // Stored during PostConstruct for later use
}

// Inspect logs a formatted message using the internal logger and the parent's identity
func (b *BaseWorker) Inspect(message string) {
    b.logger.Info(fmt.Sprintf("[%s] %s", b.worker.WorkerName(), message))
}

// Embedded hook: receives the parent instance and verifies compliance
func (b *BaseWorker) PostConstruct(parent any) Error {
    worker, ok := parent.(Worker)
    if !ok {
        return NewError("LifecycleError", "Parent struct must implement the Worker interface")
    }

    // Store the strongly-typed parent reference
    b.worker = worker

    b.logger.Info(fmt.Sprintf("BaseWorker successfully attached to: %s", worker.WorkerName()))
    return nil
}

// 3. Define the actual implementer
type EmailWorker struct {
    Component
    BaseWorker // Triggers the hierarchical hook and provides the Inspect() method

    workerName string
}

// Instantiation Phase
func (e *EmailWorker) New() *EmailWorker {
    e.workerName = "TransactionalEmailWorker"
    return e
}

// Fulfills the Worker interface for BaseWorker
func (e *EmailWorker) WorkerName() string {
    return e.workerName
}

// Initialization Phase (Parent hook takes no arguments)
func (e *EmailWorker) PostConstruct() Error {
    // Because BaseWorker is embedded, EmailWorker inherits the Inspect() method!
    e.Inspect("EmailWorker is fully initialized and ready to process emails.")
    return nil
}
```

### Startup Tasks (`InitializingTask`)

At the end of `ctx.Initialize()` — strictly after all Beams have been wired and every `PostConstruct()` hook has completed — Rays executes all singleton `Stereotype` Beam methods annotated with `InitializingTask` concurrently within the configured scheduler worker pool (`rays.scheduler.pool`).

Use `InitializingTask` for one-shot boot operations such as database schema migrations or cache warming that must finish before `ctx.Run()` starts background `ScheduledTask`s or long-running `BeamRunner`s (such as HTTP servers).

Place `InitializingTask` inside an anonymous struct as the sole argument of a singleton `Stereotype` Beam method. Struct tags are not permitted on `InitializingTask`, and the method may return nothing, `error`, or `lang.Error`. If any `InitializingTask` returns a non-nil error, panics, or receives `SIGINT`/`SIGTERM`, remaining queued startup tasks are canceled, teardown (`BeamPreDestroy` / `BeamShutdown`) runs, and `ctx.Initialize()` returns the error so `main()` can exit with a non-zero status code.

```go
import (
    "gorm.io/gorm"
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/lang"
)

type DbMigrator struct {
    Service
    db *gorm.DB `@:"Inject"`
}

func (m *DbMigrator) Migrate(
    _ struct {
        InitializingTask
    },
) Error {
    return Try(func() {
        RaiseErr(m.db.AutoMigrate(&User{}))
        RaiseErr(m.db.AutoMigrate(&Todo{}))
    })
}
```

## Phase 3: Runtime (`ScheduledTask` and `BeamRunner`)

When `ctx.Run()` is called in `main.go`:

1. If `rays.scheduler.init.exitAfter` is `true`, `ctx.Run()` skips starting the scheduler and all `BeamRunner`s, performs container teardown, and returns immediately (ideal for one-shot Kubernetes migration Jobs).
2. Otherwise, if `rays.scheduler.enabled` is `true`, Rays starts the task scheduler and starts all `ScheduledTask` methods (recurring `Cron`, `FixedRate`, `FixedDelay`, or one-shot untagged `ScheduledTask`, each with optional `InitialDelay`).
3. Finally, all `Application` Beams implementing `BeamRunner` have their `Run(wg *sync.WaitGroup)` method invoked.

### Scheduler & Init Configuration

Default configuration is provided under `rays.scheduler`:

```yaml
rays:
  scheduler:
    enabled: true        # Enable ScheduledTask methods (set false on non-leader replicas)
    pool: 10             # Maximum concurrent workers shared by InitializingTask and ScheduledTask
    init:
      enabled: true      # Execute InitializingTask methods at the end of Initialize()
      exitAfter: false   # Return immediately from Run() after InitializingTasks complete
```

For example, in Kubernetes you can run the same binary as a pre-deploy migration `Job` (`RAYS_SCHEDULER_INIT_ENABLED=true`, `RAYS_SCHEDULER_INIT_EXITAFTER=true`), then deploy a `StatefulSet` where pod `0` runs the scheduler (`RAYS_SCHEDULER_INIT_ENABLED=false`, `RAYS_SCHEDULER_ENABLED=true`) and pods `1..N` only serve requests (`RAYS_SCHEDULER_INIT_ENABLED=false`, `RAYS_SCHEDULER_ENABLED=false`).

### Scheduled Tasks (`ScheduledTask`)

Embed `ScheduledTask` in an anonymous struct as the sole argument of a void method on a singleton `Stereotype` Beam to register recurring (`Cron`, `FixedRate`, `FixedDelay`) or one-shot (untagged) background tasks, optionally delayed by `InitialDelay`:

```go
type CleanupService struct {
    Service
}

func (s *CleanupService) PurgeExpired(
    _ struct {
        ScheduledTask `FixedDelay:"5m" InitialDelay:"10s"`
    },
) {
    // Runs periodically inside the scheduler pool once ctx.Run() starts
}
```

#### Untagged `ScheduledTask` (One-Shot Background Task)

When `ScheduledTask` has **no scheduling tag** (`Cron`, `FixedRate`, or `FixedDelay`) — either completely untagged or with only `InitialDelay` — Rays registers it as a **one-shot background task** that executes once inside the scheduler worker pool after `ctx.Run()` starts the scheduler:

```go
func (s *CacheService) WarmInBackground(
    _ struct {
        ScheduledTask `InitialDelay:"2s"` // Or bare `ScheduledTask` to run immediately on Run()
    },
) {
    // Runs once asynchronously in the scheduler pool alongside BeamRunners
}
```

How an untagged `ScheduledTask` differs from `InitializingTask`:

* **Non-blocking & asynchronous:** It starts during `ctx.Run()` (concurrently with `BeamRunner`s and other `ScheduledTask`s) rather than blocking `ctx.Initialize()`.
* **Fire-and-forget:** It must have no return value; panics are recovered and logged without aborting container startup.
* **Scheduler-gated:** It is controlled by `rays.scheduler.enabled` (not `rays.scheduler.init.enabled`) and is skipped when `rays.scheduler.init.exitAfter` is `true`.
* **Runtime lifetime & shutdown:** Because it is registered with the scheduler, it keeps `ctx.Run()` alive until a termination signal or shutdown occurs. If shutdown occurs before `InitialDelay` elapses, the task is canceled before starting; if it is already running, shutdown waits for it to finish before running `PreDestroy()` and `Shutdown()`.

### Long-Running Workers (`BeamRunner`)

Beams that embed the `Application` stereotype (or a stereotype derived from `Application`) and implement the `BeamRunner` interface will have their `Run(wg *sync.WaitGroup)` method executed when `ctx.Run()` starts (unless `rays.scheduler.init.exitAfter` is `true`). Beams with other stereotypes (such as `Component` or `Service`) do not qualify as `BeamRunner`s even if they define a `Run(wg *sync.WaitGroup)` method.

When publishing a runner from a `Configuration` factory method, the method's **declared return type** must itself satisfy `BeamRunner` (for example, `BeamRunner`, an interface embedding `Application` and `Run(*sync.WaitGroup)`, or a concrete `*Struct` pointer embedding `Application`). Returning a qualifying concrete value behind a narrower interface that does not embed `Application` registers the Beam under that narrower interface, so `ctx.Run()` will not treat it as a `BeamRunner`.

This hook is specifically designed for long-running processes (like HTTP servers or Kafka consumers). The WaitGroup keeps the main application thread alive while your background workers execute.

```go
import (
    "sync"
    "time"
    . "github.com/BeamFoundry/rays/pkg/core"
)

type MetricsWorker struct {
    Application
    logger Logging `@:"Inject"`
}

// Fulfills the BeamRunner interface
func (m *MetricsWorker) Run(wg *sync.WaitGroup) {
    wg.Add(1) // 1. Register this worker with the global WaitGroup

    go func() {
        defer wg.Done() // 2. Ensure we decrement the WaitGroup when finished

        m.logger.Info("Metrics Worker started...")

        // Background loop logic goes here...
        for {
            time.Sleep(10 * time.Second)
            // m.flushMetrics()
        }
    }()
}
```

## Phase 4: Shutdown (`BeamPreDestroy` and `BeamShutdown`)

When `ctx.Run()` receives a termination signal (`SIGINT` / `SIGTERM`), finishes all `BeamRunner`s (and has no scheduled tasks keeping it alive), exits early via `rays.scheduler.init.exitAfter`, or is stopped via `TestingContext.Shutdown()` in tests (and likewise when an `InitializingTask` fails during `ctx.Initialize()`), Rays performs teardown in the following order:

1. **Scheduler Stop**: Stops the task scheduler, waiting for any in-flight tasks to complete without starting new ones.
2. **`BeamPreDestroy`**: `PreDestroy() Error` — invoked on all initialized singleton Beams to flush pending work and release resources.
3. **`BeamShutdown`**: `Shutdown() Error` — invoked on all initialized singleton Beams after `PreDestroy()` hooks have completed.

Prototype Beams and uninitialized singletons are skipped. If multiple Beams return an error from `PreDestroy()` or `Shutdown()`, all remaining Beams still run their cleanup and each error is logged.

```go
import (
    . "github.com/BeamFoundry/rays/pkg/core"
    . "github.com/BeamFoundry/rays/pkg/lang"
)

type TelemetryExporter struct {
    Component
}

// Fulfills the BeamPreDestroy interface
func (t *TelemetryExporter) PreDestroy() Error {
    return t.flushAndClose()
}
```

