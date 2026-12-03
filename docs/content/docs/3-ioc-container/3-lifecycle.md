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

If any hook returns an `Error`, initialization stops immediately and subsequent hooks are not called.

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

### Startup Tasks (`LaunchTask`)

At the end of `ctx.Initialize()` — strictly after all Beams have been wired and every `PostConstruct()` hook has completed — Rays executes all singleton `Stereotype` Beam methods annotated with `LaunchTask` concurrently within the configured scheduler worker pool (`rays.scheduler.pool`).

Use `LaunchTask` for one-shot boot operations such as database schema migrations or cache warming that must finish before `ctx.Run()` starts background `Scheduled` tasks or long-running `BeamRunner`s (such as HTTP servers).

Place `LaunchTask` inside an anonymous struct as the sole argument of a singleton `Stereotype` Beam method. Struct tags are not permitted on `LaunchTask`, and the method may return nothing, `error`, or `lang.Error`. If any `LaunchTask` returns a non-nil error, panics, or receives `SIGINT`/`SIGTERM`, remaining queued launch tasks are canceled, teardown (`BeamPreDestroy` / `BeamShutdown`) runs, and `ctx.Initialize()` returns the error so `main()` can exit with a non-zero status code.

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
        LaunchTask
    },
) Error {
    return Try(func() {
        RaiseErr(m.db.AutoMigrate(&User{}))
        RaiseErr(m.db.AutoMigrate(&Todo{}))
    })
}
```

## Phase 3: Runtime (`Scheduled` and `BeamRunner`)

When `ctx.Run()` is called in `main.go`:

1. If `rays.scheduler.launch.exitAfter` is `true`, `ctx.Run()` skips starting the scheduler and all `BeamRunner`s, performs container teardown, and returns immediately (ideal for one-shot Kubernetes migration Jobs).
2. Otherwise, if `rays.scheduler.enabled` is `true`, Rays starts the task scheduler and launches all `Scheduled` tasks (`cron`, `fixedRate`, `fixedDelay`, or one-shot bare `Scheduled`, with optional `initialDelay`).
3. Finally, all Beams implementing `BeamRunner` have their `Run(wg *sync.WaitGroup)` method invoked.

### Scheduler & Launch Configuration

Default configuration is provided under `rays.scheduler`:

```yaml
rays:
  scheduler:
    enabled: true        # Enable Scheduled tasks (set false on non-leader replicas)
    pool: 10             # Maximum concurrent workers shared by LaunchTask and Scheduled tasks
    launch:
      enabled: true      # Execute LaunchTask methods at the end of Initialize()
      exitAfter: false   # Return immediately from Run() after LaunchTasks complete
```

For example, in Kubernetes you can run the same binary as a pre-deploy migration `Job` (`RAYS_SCHEDULER_LAUNCH_ENABLED=true`, `RAYS_SCHEDULER_LAUNCH_EXITAFTER=true`), then deploy a `StatefulSet` where pod `0` runs the scheduler (`RAYS_SCHEDULER_LAUNCH_ENABLED=false`, `RAYS_SCHEDULER_ENABLED=true`) and pods `1..N` only serve requests (`RAYS_SCHEDULER_LAUNCH_ENABLED=false`, `RAYS_SCHEDULER_ENABLED=false`).

### Scheduled Tasks (`Scheduled`)

Embed `Scheduled` in an anonymous struct as the sole argument of a void method on a singleton `Stereotype` Beam to register recurring (`cron`, `fixedRate`, `fixedDelay`) or one-shot (no schedule tag) background tasks, optionally delayed by `initialDelay`:

```go
type CleanupService struct {
    Service
}

func (s *CleanupService) PurgeExpired(
    _ struct {
        Scheduled `fixedDelay:"5m" initialDelay:"10s"`
    },
) {
    // Runs periodically inside the scheduler pool once ctx.Run() starts
}
```

### Long-Running Workers (`BeamRunner`)

Beams that implement the `BeamRunner` interface will have their `Run(wg *sync.WaitGroup)` method executed when `ctx.Run()` starts (unless `rays.scheduler.launch.exitAfter` is `true`).

This hook is specifically designed for long-running processes (like HTTP servers or Kafka consumers). The WaitGroup keeps the main application thread alive while your background workers execute.

```go
import (
    "sync"
    "time"
    . "github.com/BeamFoundry/rays/pkg/core"
)

type MetricsWorker struct {
    Component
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

When `ctx.Run()` receives a termination signal (`SIGINT` / `SIGTERM`), finishes all `BeamRunner`s (and has no scheduled tasks keeping it alive), exits early via `rays.scheduler.launch.exitAfter`, or is stopped via `TestingContext.Shutdown()` in tests (and likewise when a `LaunchTask` fails during `ctx.Initialize()`), Rays performs teardown in the following order:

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

