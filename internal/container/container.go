package container

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"reflect"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/BeamFoundry/rays/internal/boot"
	"github.com/BeamFoundry/rays/internal/services"
	"github.com/timandy/routine"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/BeamFoundry/rays/pkg/messaging"
)

const defaultShutdownTimeout = 30 * time.Second

type bootState struct {
	teardownErr Error
	cancelCh    chan struct{}
	done        chan struct{}
}

type Container struct {
	*boot.BootLoader
	*Registry
	scanfor         reflect.Type
	shutdownErr     Error
	runLocal        routine.ThreadLocal[bool]
	listenerLocal   routine.ThreadLocal[bool]
	shutdownCh      chan struct{}
	cleanupDone     chan struct{}
	boot            *bootState
	subCancel       context.CancelFunc
	subscriptions   []messaging.Subscription
	listenerGen     uint64
	activeListeners sync.WaitGroup
	lock            sync.Mutex
	runLock         sync.Mutex
	initialized     atomic.Int32
	listenersClosed atomic.Bool
	listenersReady  bool
	scanning        bool
	// filterScan  func(pkgName string) bool
}

var (
	_                   ContainerConfiguration = &Container{}
	notifySignalContext                        = signal.NotifyContext
	shutdownTimeout                            = defaultShutdownTimeout
)

var _container = &Container{
	BootLoader:    boot.NewBootLoader(),
	Registry:      NewRegistry(),
	scanfor:       reflect.TypeFor[Stereotype](),
	runLocal:      routine.NewThreadLocal[bool](),
	listenerLocal: routine.NewThreadLocal[bool](),
}

func GetContainer() *Container {
	return _container
}

func (this *Container) EnableScanning() {
	this.scanning = true
}

func (this *Container) AddBeamFor(ptr any) (Beam, Error) {
	if this.isInitialized() {
		return nil, NewError("InitializationError", "Container is already initialized")
	}
	return this.Registry.AddBeamFor(ptr)
}

func (this *Container) ConfigValue(key string) (string, bool) {
	v, err := this.GetConfigValue(key)
	if err != nil {
		return "", false
	}
	return v, true
}

func (this *Container) ConfigUnmarshall(path string, object any) Error {
	if sub, err := this.GetSubConfig(path); err != nil {
		err.LogError()
		return err
	} else if err := sub.Unmarshal(object); err != nil {
		return err
	}
	return nil
}

func (this *Container) isInitialized() bool {
	return this.initialized.CompareAndSwap(1, 1)
}

func (this *Container) SetScanFor(rtype reflect.Type) {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.scanfor = rtype
}

func (this *Container) GetMethodAnnotedType(method *reflect.Method) (reflect.Type, reflect.Value) {
	if method.Type.NumIn() <= 1 {
		return nil, reflect.Value{}
	}
	t := method.Type.In(1)
	if t.Kind() == reflect.Struct {
		t = reflect.PointerTo(t)
	}
	if t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return nil, reflect.Value{}
	}

	// Not an anonymous struct
	if t.Elem().Name() != "" || t.Elem().PkgPath() != "" {
		return nil, reflect.Value{}
	}

	value := reflect.New(t.Elem())
	annotatedType := value.Type()

	if method.Type.In(1).Kind() == reflect.Struct {
		value = value.Elem()
	}
	return annotatedType, value
}

// InjectMethodAnnotedValue() will inject a reflect.Value, as created by [GetMethodAnnotedType]
func (this *Container) InjectMethodAnnotedValue(value reflect.Value, parent any) Error {
	if value.Type().Kind() == reflect.Struct {
		if !value.CanAddr() {
			return NewError("IllegalArgumentError", "Unable to address struct")
		}
		value = value.Addr()
	}
	beamBuilder, err := NewBeamBuilder(value.Interface())
	if err != nil {
		return err
	}
	beam, err := beamBuilder.Build()
	if err != nil {
		return err
	}
	return Try(func() {
		instance := NewInstance(beam)
		RaiseErr(instance.Create(context.Background()))
		RaiseErr(instance.Inject())
		RaiseErr(instance.InitializeWithParent(parent))
	})
}

func (this *Container) Initialize() Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError("InitializationError", "Container is already initialized")
	}

	// 1. Initializing configuration & logging via BootLoader
	if err := this.Boot(); err != nil {
		return err
	}

	// 2. Scan for Stereotype
	if this.scanning || flag.Lookup("test.v") == nil {
		bp := reflect.TypeFor[BeamProvider]()
		filterScan := func(t reflect.Type) bool {
			if t.Kind() == reflect.Struct && DefaultTypeCache.HasAnnotation[IgnoreScanning](t) {
				return true
			}
			if String(t.PkgPath()).Contains("test") {
				return true
			}
			return false
		}
		for _, t := range DefaultTypeCache.FindTypesImplementingInterface(this.scanfor) {
			if t.Implements(bp) {
				services.Get().Logger.Debug("Beam scanning skipping provider beam", "type", t.String())
				continue
			} else if filterScan(t.Elem()) && !filterScan(this.scanfor) {
				services.Get().Logger.Trace("Beam scanning skipping filtered beam", "type", t.String())
				continue
			}
			services.Get().Logger.Debug("Beam scanning found beam", "type", t.String())
			if _, err := this.AddBeamFor(t); err != nil {
				err.LogError()
				if isFatalScanError(err) {
					return err
				}
			}
		}
	}

	// 3. Filter Conditional Beams
	if err := this.filterConditionalBeams(); err != nil {
		return err
	}

	// 4. Run Beam Initialization loop
	creatableBeams := this.GetAllCreateableBeams()
	creatable := len(creatableBeams)
	for creatable > 0 {
		var created int
		for _, beam := range creatableBeams {
			if err := this.CreateBeam(beam); err != nil {
				if err.Name() == "InvalidBeamError" {
					services.Get().Logger.Trace("Beam not yet createable", "message", err.Message(), "qualifier", beam.Attributes()[QualifierAttribute])
				} else {
					err.LogError()
				}
			} else {
				created++
			}
		}

		for _, beam := range this.GetAllInjectableBeams() {
			// If parent beam, initialize it now.
			if this.IsParentBeam(beam) {
				if err := this.InjectBeam(beam); err == nil {
					if err := this.InitializeBeam(beam); err != nil {
						err.LogError()
						return err
					}
					services.Get().Logger.Debug("Initializing parent beam", "type", beam.Type())
				}
			}
		}

		creatableBeams = this.GetAllCreateableBeams()
		if created == 0 && len(creatableBeams) > 0 && len(creatableBeams) == creatable {
			err := NewError("BeamCreationError", fmt.Sprintf("Unable to create more beams, %d remaining", len(creatableBeams)))
			err.LogError()
			for _, beam := range creatableBeams {
				services.Get().Logger.Error("BeamCreationError: Beam not created", "qualifier", beam.Attributes()[QualifierAttribute], "type", beam.Type())
			}
			return err
		}
		creatable = len(creatableBeams)
	}

	//nolint:gocritic // May be needed to reactive.
	/*
		for _, beam := range this.GetAllBeams() {
			instance := this.GetBeamDefaultInstance(beam)
			if instance.Status() < Created {
				err := NewError("BeamCreationError", fmt.Sprintf("Beam not created : %s, %v", beam.Attributes()[QualifierAttribute], beam.Type()))
				err.LogError()
				return err
			}
		}
	*/

	services.Get().Logger.Info("All beam created")

	injectableBeams := this.GetAllInjectableBeams()
	injectable := len(injectableBeams)

	for injectable > 0 {
		var injected int

		for _, beam := range injectableBeams {
			if err := this.InjectBeam(beam); err == nil {
				injected++
			}
		}

		injectableBeams = this.GetAllInjectableBeams()
		if injected == 0 && len(injectableBeams) > 0 && len(injectableBeams) == injectable {
			err := NewError("BeamInjectionError", fmt.Sprintf("Unable to inject more beams, %d remaining", len(injectableBeams)))
			err.LogError()
			for _, beam := range injectableBeams {
				NewError("BeamInjectionError", "Unable to inject beam", "type", beam.Type()).LogError()
			}
			return err
		}
		injectable = len(injectableBeams)
	}

	//nolint:gocritic // May be needed to reactive.
	/*
		for _, beam := range this.GetAllBeams() {
			instance := this.GetBeamDefaultInstance(beam)
			if instance.Status() < Injected {
				err := NewError("BeamInjectError", fmt.Sprintf("Beam not injected : %s, %v", beam.Attributes()[QualifierAttribute], beam.Type()))
				err.LogError()
				return err
			}
		}
	*/
	services.Get().Logger.Info("All beam injected")

	initPasses := []func(Beam) bool{
		func(beam Beam) bool {
			if beam.Type().Kind() != reflect.Interface && DefaultTypeCache.HasAnnotation[ConfigurationProperties](beam.Type()) {
				services.Get().Logger.Debug("Initializing ConfigurationProperties beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			init := false
			if this.IsChildBeam(beam) && DefaultTypeCache.HasAnnotation[Configuration](this.GetBeamParent(beam).Type()) {
				if beam.Type().Kind() == reflect.Interface {
					init = true
				} else if beam.Type().Kind() == reflect.Pointer && beam.Type().Elem().Kind() == reflect.Struct {
					if !DefaultTypeCache.HasAnnotation[Stereotype](beam.Type().Elem()) {
						init = true
					}
				}
			}
			if init {
				services.Get().Logger.Debug("Initializing Configuration beam", "type", beam.AnnotatedType())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			if DefaultTypeCache.FindFieldForInterface[Component](beam.Type()) != nil {
				services.Get().Logger.Debug("Initializing Component beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			if DefaultTypeCache.FindFieldForInterface[Repository](beam.Type()) != nil {
				services.Get().Logger.Debug("Initializing Repository beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			if DefaultTypeCache.FindFieldForInterface[Service](beam.Type()) != nil {
				services.Get().Logger.Debug("Initializing Service beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			if DefaultTypeCache.FindFieldForInterface[Controller](beam.Type()) != nil {
				services.Get().Logger.Debug("Initializing Controller beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			if DefaultTypeCache.FindFieldForInterface[Application](beam.Type()) != nil {
				services.Get().Logger.Debug("Initializing Application beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			if DefaultTypeCache.FindFieldForInterface[Stereotype](beam.Type()) != nil {
				services.Get().Logger.Debug("Initializing Stereotype beam", "type", beam.Type())
				return true
			}
			return false
		},
		func(beam Beam) bool {
			services.Get().Logger.Trace("Initializing remaining beam", "type", beam.Type())
			return true
		},
	}

	for _, filter := range initPasses {
		if err := this.initializeBeams(filter); err != nil {
			return err
		}
	}

	for _, beam := range this.GetAllBeams() {
		instance := this.GetBeamDefaultInstance(beam)
		if instance.Status().Compare(InstanceStatus{}.New().INITIALIZED) != 0 {
			return NewError("InitializationError", fmt.Sprintf("Beam not initialized : %s, %v", beam.Attributes()[QualifierAttribute], beam.Type()))
		}
	}

	services.Get().Logger.Info("All beam initialized")
	// Look for InitializingTask and ScheduledTask tasks.
	if err := this.registerSchedulerTasks(); err != nil {
		//nolint:errcheck // Teardown errors are already logged inside cleanup
		_ = this.Shutdown()
		return err
	}

	// Discover, validate, and resolve declarative MessageListener methods before boot tasks
	// so misconfigurations fail fast without starting broker delivery prematurely.
	pendingListeners, err := this.prepareMessageListeners()
	if err != nil {
		//nolint:errcheck // Teardown errors are already logged inside cleanup
		_ = this.Shutdown()
		return err
	}

	if this.launchTasksEnabled() {
		this.runLock.Lock()
		if this.cleanupDone != nil {
			this.runLock.Unlock()
			//nolint:errcheck // Teardown errors are already logged inside cleanup
			_ = this.Shutdown()
			return NewError("InitializationError", "Container is shut down")
		}
		bootCancelCh := make(chan struct{})
		state := &bootState{
			cancelCh: bootCancelCh,
			done:     make(chan struct{}),
		}
		this.boot = state
		this.runLock.Unlock()

		ctx, stopSignals := notifySignalContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		bootErr := this.Scheduler().RunBootTasks(ctx.Done(), bootCancelCh)
		stopSignals()

		this.runLock.Lock()
		shutdownRequested := state.cancelCh == nil
		this.boot = nil
		this.runLock.Unlock()

		if bootErr != nil || shutdownRequested {
			if bootErr != nil {
				services.Get().Logger.Error("InitializingTask failed, aborting Initialize()", "error", bootErr)
			}
			state.teardownErr = this.Shutdown()
			close(state.done)
			return bootErr
		}
		close(state.done)
	}

	// Start broker delivery only after all Beams and InitializingTasks have succeeded.
	if err := this.startMessageListeners(pendingListeners); err != nil {
		//nolint:errcheck // Teardown errors are already logged inside cleanup
		_ = this.Shutdown()
		return err
	}

	// Set Initialized
	this.initialized.Store(1)
	return nil
}

func (this *Container) schedulerEnabled() bool {
	return this.SchedulerProperties().Enabled()
}

func (this *Container) launchTasksEnabled() bool {
	return this.SchedulerProperties().Init().Enabled()
}

func (this *Container) exitAfterLaunchTasks() bool {
	return this.SchedulerProperties().Init().ExitAfter()
}

func (this *Container) filterConditionalBeams() Error {
	filterConditionalBeams := func(includePostEvent bool) Error {
		// Remove "parent" beam if it does not evaluate his condition
		for _, beam := range this.GetAllBeams() {
			if this.IsChildBeam(beam) {
				continue
			}
			condition, hasCondition, err := this.GetBeamCondition(beam, includePostEvent)
			if err != nil {
				err.LogError("beam", beam.Type())
				return err
			}
			if hasCondition {
				ok, err := condition.EvaluateBeamCondition(beam, this)
				if err != nil {
					err.LogError("beam", beam.Type())
					return err
				}
				if !ok {
					services.Get().Logger.Debug("Removing (parent) beam has its condition evaluates to false", "type", beam.Type(), "qualifier", beam.Attributes()[QualifierAttribute])
					this.UnregisterBeam(beam)
					for _, child := range this.GetBeamChildren(beam) {
						services.Get().Logger.Debug("Removing (child) beam has its condition evaluates to false", "type", child.Type(), "qualifier", child.Attributes()[QualifierAttribute])
						this.UnregisterBeam(child)
					}
				}
			}
		}

		// Remove remaining "child" beam if it does not evaluate his condition
		for _, beam := range this.GetAllBeams() {
			if !this.IsChildBeam(beam) {
				continue
			}
			condition, hasCondition, err := this.GetBeamCondition(beam, includePostEvent)
			if err != nil {
				err.LogError("beam", beam.Type())
				return err
			}
			if hasCondition {
				ok, err := condition.EvaluateBeamCondition(beam, this)
				if err != nil {
					err.LogError("beam", beam.Type())
					return err
				}
				if !ok {
					services.Get().Logger.Debug("Removing child beam has its condition evaluates to false", "type", beam.Type(), "qualifier", beam.Attributes()[QualifierAttribute])
					this.UnregisterBeam(beam)
				}
			}
		}
		return nil
	}
	if err := filterConditionalBeams(false); err != nil {
		return err
	}
	return filterConditionalBeams(true)
}

func (this *Container) initializeBeams(filter func(Beam) bool) Error {
	for _, beam := range this.GetAllInitializableBeams() {
		if filter(beam) {
			instance := this.GetBeamDefaultInstance(beam)
			if err := instance.Initialize(); err != nil {
				err.LogError()
				return err
			}
		}
	}
	return nil
}

// WrapLoggingHandler registers a wrapper function to decorate the active slog.Handler
// before initialization completes. Calls after the container is initialized are ignored.
func (this *Container) WrapLoggingHandler(wrapper func(slog.Handler) slog.Handler) {
	if this.isInitialized() {
		return
	}
	this.BootLoader.WrapLoggingHandler(wrapper)
}

// Reset drains any active [Container.Run] or in-progress [Container.Shutdown], stops the
// scheduler, and restores the container, registry, and bootloader to their initial uninitialized
// state. Reset is intended for test teardown and must not be called from inside a scheduler
// worker or concurrently with a new [Container.Initialize] or [Container.Run] call.
func (this *Container) Reset() {
	if this.Scheduler().InWorker() || this.listenerLocal.Get() {
		services.Get().Logger.Error("Container.Reset() cannot be called from inside a scheduler worker or message listener, ignoring")
		return
	}

	this.runLock.Lock()
	active := this.cleanupDone != nil || this.boot != nil
	this.runLock.Unlock()
	if active {
		//nolint:errcheck // Teardown errors are already logged inside cleanup
		_ = this.Shutdown()
	}

	// Stop any tasks queued or launched outside Run before acquiring Container.lock or resetting Registry
	// so active tasks cannot deadlock against Reset or observe half-reset state.
	this.Scheduler().Stop()
	//nolint:errcheck // Best-effort cleanup of active message listeners on container reset
	_ = this.closeMessageListeners()

	this.lock.Lock()
	defer this.lock.Unlock()
	// Re-close listeners under Container.lock to drain any registration that was in-flight
	// during an overlapping Initialize call before clearing the registry.
	//nolint:errcheck // Best-effort cleanup of listeners before resetting registry
	_ = this.closeMessageListeners()
	this.Registry.Reset()
	this.BootLoader.Reset()
	this.runLock.Lock()
	this.shutdownCh = nil
	this.cleanupDone = nil
	this.boot = nil
	this.shutdownErr = nil
	this.listenerGen++
	this.listenersReady = false
	this.listenersClosed.Store(false)
	this.runLock.Unlock()
	this.initialized.Store(0)
	this.scanning = false
	this.scanfor = reflect.TypeFor[Stereotype]()
}

// Run starts the task scheduler (when enabled) and all [BeamRunner] Beams, blocking until all runners exit,
// an OS termination signal (SIGINT/SIGTERM) arrives, or [Container.Shutdown] is invoked.
// When "rays.scheduler.init.exitAfter" is true, Run skips starting the scheduler and [BeamRunner]s,
// executes container teardown, and returns immediately.
// Run aborts without starting tasks or runners if the container is not initialized, has already been
// started or shut down (until [Container.Reset] is called), or if the scheduler is already stopped.
func (this *Container) Run() {
	if !this.isInitialized() {
		services.Get().Logger.Error("Container is not initialized, aborting Run()")
		return
	}

	shutdownCh := make(chan struct{})
	cleanupDone := make(chan struct{})

	this.runLock.Lock()
	if this.cleanupDone != nil {
		this.runLock.Unlock()
		services.Get().Logger.Error("Container is already running or shut down, aborting Run()")
		return
	}
	sched := this.Scheduler()
	exitAfter := this.exitAfterLaunchTasks()
	schedEnabled := this.schedulerEnabled()
	hasTasks := false
	if !exitAfter && schedEnabled {
		// Start the scheduler synchronously before launching BeamRunners so recurring
		// Schedule*Task calls are rejected and dynamic LaunchTask calls execute immediately.
		// Checked before claiming cleanupDone so a stopped scheduler leaves Shutdown() unblocked.
		hasTasks = sched.HasTasks()
		if !sched.StartAsync() {
			this.runLock.Unlock()
			services.Get().Logger.Error("Scheduler is already stopped, aborting Run()")
			return
		}
	}
	this.shutdownCh = shutdownCh
	this.cleanupDone = cleanupDone
	this.shutdownErr = nil
	this.runLock.Unlock()

	this.runLocal.Set(true)
	defer this.runLocal.Remove()

	if exitAfter {
		err := this.cleanup()
		this.runLock.Lock()
		this.shutdownErr = err
		this.shutdownCh = nil
		this.runLock.Unlock()
		close(cleanupDone)
		return
	}

	ctx, stopSignals := notifySignalContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var wg sync.WaitGroup
	runner := reflect.TypeFor[BeamRunner]()

	for _, beam := range this.FindBeams(runner) {
		instance := this.GetBeamDefaultInstance(beam)
		if run, ok := instance.Get().(BeamRunner); ok {
			run.Run(&wg)
			if isClosed(shutdownCh) {
				break
			}
		}
	}

	if hasTasks {
		wg.Go(sched.Wait)
	}

	// Waiting for all runners in a goroutine so OS signals or Shutdown() can unblock Run()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
	case <-shutdownCh:
	}

	err := this.cleanup()

	waitCtx, cancelWait := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelWait()
	select {
	case <-done:
	case <-waitCtx.Done():
		services.Get().Logger.Warn("Container shutdown timed out waiting for runners to exit")
	}

	this.runLock.Lock()
	this.shutdownErr = err
	this.shutdownCh = nil
	this.runLock.Unlock()
	close(cleanupDone)
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// Shutdown triggers and waits for container teardown (stopping the scheduler and invoking
// [BeamPreDestroy.PreDestroy] followed by [BeamShutdown.Shutdown] on initialized singleton Beams).
//
// Teardown executes at most once per initialization cycle (until [Container.Reset] is called):
//   - If [InitializingTask] boot tasks are running in [Container.Initialize], Shutdown cancels remaining
//     boot tasks (returning nil immediately if invoked from inside a scheduler worker so active
//     tasks can finish without deadlocking, or waiting for boot tasks and teardown to complete
//     when invoked externally).
//   - If [Container.Run] is active, Shutdown unblocks Run and waits for its teardown to complete
//     (unless invoked from inside a scheduler worker or synchronously from Run/teardown, in which
//     case it signals teardown and returns nil immediately without deadlocking on its own completion).
//   - If [Container.Run] has already completed or Shutdown was already called, Shutdown returns
//     the recorded teardown error without rerunning singleton hooks.
//   - If [Container.Run] was never called, Shutdown runs teardown directly once and records the result.
func (this *Container) Shutdown() Error {
	this.runLock.Lock()
	if state := this.boot; state != nil {
		if state.cancelCh != nil {
			close(state.cancelCh)
			state.cancelCh = nil
		}
		this.runLock.Unlock()
		if this.Scheduler().InWorker() || this.runLocal.Get() || this.listenerLocal.Get() {
			return nil
		}
		<-state.done
		return state.teardownErr
	}

	done := this.cleanupDone
	if done != nil {
		if this.shutdownCh != nil {
			close(this.shutdownCh)
			this.shutdownCh = nil
		}
		this.runLock.Unlock()
		if this.Scheduler().InWorker() || this.runLocal.Get() || this.listenerLocal.Get() {
			return nil
		}
		<-done
		this.runLock.Lock()
		err := this.shutdownErr
		this.runLock.Unlock()
		return err
	}

	cleanupDone := make(chan struct{})
	this.cleanupDone = cleanupDone
	this.runLock.Unlock()

	if this.listenerLocal.Get() {
		go func() {
			//nolint:errcheck // Teardown error is recorded on Container.shutdownErr
			_ = this.runDirectTeardown(cleanupDone)
		}()
		return nil
	}
	return this.runDirectTeardown(cleanupDone)
}

func (this *Container) runDirectTeardown(cleanupDone chan struct{}) Error {
	this.runLocal.Set(true)
	defer this.runLocal.Remove()

	err := this.cleanup()

	this.runLock.Lock()
	this.shutdownErr = err
	this.runLock.Unlock()
	close(cleanupDone)
	return err
}

// cleanup stops the scheduler and then invokes [BeamPreDestroy.PreDestroy] followed by
// [BeamShutdown.Shutdown] on all initialized singleton Beams.
func (this *Container) cleanup() Error {
	this.Scheduler().Stop()

	firstErr := this.closeMessageListeners()
	singleton := BeamScope{}.New().SINGLETON
	initialized := InstanceStatus{}.New().INITIALIZED

	var initializedSingletons []any
	for _, beam := range this.GetAllBeams() {
		if beam.Scope() != singleton {
			continue
		}
		instance := this.GetBeamDefaultInstance(beam)
		if instance == nil || instance.Status().Compare(initialized) < 0 {
			continue
		}
		initializedSingletons = append(initializedSingletons, instance.Get())
	}

	for _, obj := range initializedSingletons {
		if pd, ok := obj.(BeamPreDestroy); ok {
			if err := pd.PreDestroy(); err != nil {
				err.LogError()
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	for _, obj := range initializedSingletons {
		if sd, ok := obj.(BeamShutdown); ok {
			if err := sd.Shutdown(); err != nil {
				err.LogError()
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	return firstErr
}

func isFatalScanError(err Error) bool {
	switch err.Name() {
	case "AnnotationTagError",
		"AnnotationSchemaError",
		"BeamAttributeConflict",
		"EmptyParentBeamAttribute",
		"AmbiguousParentBeamAttribute",
		"InvalidDerivedBeamAttribute",
		"DuplicateBeamAttributeEvaluator":
		return true
	default:
		return false
	}
}
