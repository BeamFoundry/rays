package boot

import (
	"errors"

	"github.com/BeamFoundry/rays/internal/boot/scheduler"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// ScheduleTypes is an initialized ScheduleTypeEnum variable.
var ScheduleTypes = ScheduleType{}.New()

// ScheduleType is an Enum alias for [ScheduleTypeEnum].
type ScheduleType = Enum[ScheduleTypeEnum]

// ScheduleTypeEnum defines the supported task scheduling modes.
type ScheduleTypeEnum struct {
	Enum[ScheduleTypeEnum]
	CRON,
	FIXED_RATE,
	FIXED_DELAY ScheduleType
}

// InitTaskProperties holds configuration properties under the "rays.scheduler.init" namespace.
type InitTaskProperties struct {
	enabled   bool
	exitAfter bool
}

// Enabled reports whether [InitializingTask] boot tasks are enabled.
func (this *InitTaskProperties) Enabled() bool {
	return this.enabled
}

// ExitAfter reports whether [Container.Run] should return immediately after [InitializingTask] execution
// without starting scheduled tasks or [BeamRunner]s.
func (this *InitTaskProperties) ExitAfter() bool {
	return this.exitAfter
}

// SchedulerProperties holds configuration properties under the "rays.scheduler" namespace.
type SchedulerProperties struct {
	ConfigurationProperties `Name:"rays.scheduler"`
	// Maximum number of tasks that can run concurrently in the scheduler pool.
	// Defaults to scheduler.DefaultPoolSize.
	pool    int `validate:"gte=1"`
	init    InitTaskProperties
	enabled bool
}

var _, _ = any(&SchedulerProperties{}).(Stereotype)

// Pool returns the configured maximum concurrent task pool size.
func (this *SchedulerProperties) Pool() int {
	return this.pool
}

// Enabled reports whether [ScheduledTask] tasks are enabled.
func (this *SchedulerProperties) Enabled() bool {
	return this.enabled
}

// Init returns the [InitializingTask] configuration properties.
func (this *SchedulerProperties) Init() *InitTaskProperties {
	return &this.init
}

// TaskScheduler proxies [scheduler.Scheduler] using the [ScheduleType] enum and Rays [Error].
type TaskScheduler struct {
	scheduler *scheduler.Scheduler
}

// NewTaskScheduler returns a new TaskScheduler proxying the provided scheduler instance.
func NewTaskScheduler(s *scheduler.Scheduler) *TaskScheduler {
	return &TaskScheduler{scheduler: s}
}

// PoolSize returns the fixed maximum number of tasks that can execute concurrently.
func (this *TaskScheduler) PoolSize() int {
	return this.scheduler.PoolSize()
}

// HasTasks reports whether at least one task has been scheduled or launched on this scheduler.
func (this *TaskScheduler) HasTasks() bool {
	return this.scheduler.HasTasks()
}

// IsStopped reports whether [TaskScheduler.Stop] has been called.
func (this *TaskScheduler) IsStopped() bool {
	return this.scheduler.IsStopped()
}

// InWorker reports whether the calling goroutine is currently executing a task in this scheduler.
func (this *TaskScheduler) InWorker() bool {
	return this.scheduler.InWorker()
}

// ScheduleBootTask registers a one-shot boot task to be executed by [TaskScheduler.RunBootTasks]
// inside the scheduler's fixed worker pool before [TaskScheduler.Start] or [TaskScheduler.StartAsync].
func (this *TaskScheduler) ScheduleBootTask(task func() Error) Error {
	if task == nil {
		return NewErrorFrom(this.scheduler.ScheduleBootTask(nil))
	}
	return NewErrorFrom(this.scheduler.ScheduleBootTask(func() error {
		return task()
	}))
}

// RunBootTasks executes all registered boot tasks concurrently within the scheduler's fixed worker pool.
// At most two cancellation channels may be supplied; closing a cancellation channel prevents queued tasks
// from starting, while RunBootTasks still waits for any already running tasks to complete before returning.
func (this *TaskScheduler) RunBootTasks(cancelChs ...<-chan struct{}) Error {
	err := this.scheduler.RunBootTasks(cancelChs...)
	if err == nil {
		return nil
	}
	var panicErr *scheduler.BootPanicError
	if errors.As(err, &panicErr) {
		return NewWrappedError("PanicError", err)
	}
	var raysErr Error
	if errors.As(err, &raysErr) {
		return raysErr
	}
	return NewErrorFrom(err)
}

// StartAsync transitions the scheduler to the started state and launches all queued tasks without blocking.
func (this *TaskScheduler) StartAsync() bool {
	return this.scheduler.StartAsync()
}

// Wait blocks until Stop is called and all active tasks finish.
func (this *TaskScheduler) Wait() {
	this.scheduler.Wait()
}

// Start launches all queued tasks and blocks until Stop is called and all active tasks finish.
func (this *TaskScheduler) Start() {
	this.scheduler.Start()
}

// Stop signals all scheduled and pending tasks to stop and waits for active tasks to finish.
func (this *TaskScheduler) Stop() {
	this.scheduler.Stop()
}

// ScheduleTask schedules task according to scheduleType and its parameter string:
//   - CRON: a 6-field cron expression starting with seconds.
//   - FIXED_RATE: a [time.ParseDuration] string expressing the delay between two starts of the task.
//   - FIXED_DELAY: a [time.ParseDuration] string expressing the delay between the end of a task and the start of the next one.
func (this *TaskScheduler) ScheduleTask(task func(), scheduleType ScheduleType, param string) Error {
	return this.scheduleTask(task, scheduleType, param)
}

// ScheduleTaskWithInitialDelay schedules task like [TaskScheduler.ScheduleTask], waiting for
// initialDelay (a [time.ParseDuration] string) before evaluating the task schedule.
func (this *TaskScheduler) ScheduleTaskWithInitialDelay(task func(), scheduleType ScheduleType, param, initialDelay string) Error {
	return this.scheduleTask(task, scheduleType, param, initialDelay)
}

// LaunchTask launches task once inside the scheduler's fixed worker pool.
func (this *TaskScheduler) LaunchTask(task func()) Error {
	return NewErrorFrom(this.scheduler.LaunchTask(task))
}

// LaunchTaskWithInitialDelay waits for initialDelay (a [time.ParseDuration] string)
// before launching task once inside the scheduler's fixed worker pool.
func (this *TaskScheduler) LaunchTaskWithInitialDelay(task func(), initialDelay string) Error {
	return NewErrorFrom(this.scheduler.LaunchTask(task, initialDelay))
}

func (this *TaskScheduler) scheduleTask(task func(), scheduleType ScheduleType, param string, initialDelay ...string) Error {
	switch scheduleType {
	case ScheduleTypes.CRON:
		return NewErrorFrom(this.scheduler.ScheduleCronTask(task, param, initialDelay...))
	case ScheduleTypes.FIXED_RATE:
		return NewErrorFrom(this.scheduler.ScheduleFixedRateTask(task, param, initialDelay...))
	case ScheduleTypes.FIXED_DELAY:
		return NewErrorFrom(this.scheduler.ScheduleFixedDelayTask(task, param, initialDelay...))
	default:
		return NewError("IllegalArgumentError", "Unsupported schedule type", "scheduleType", scheduleType.String())
	}
}
