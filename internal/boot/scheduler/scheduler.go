// Package scheduler provides a fixed-pool concurrent task scheduler supporting
// one-shot, delayed, cron (with seconds), fixed-rate, and fixed-delay execution.
package scheduler

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/timandy/routine"
)

const (
	// DefaultPoolSize is the default maximum number of tasks that can run concurrently.
	DefaultPoolSize = 10

	errTaskNil           = "task function cannot be nil"
	errSchedulerStopped  = "scheduler is stopped"
	errSchedulerStarted  = "scheduler is already started"
	errBootTasksStarted  = "boot tasks already started"
	errBootTasksCanceled = "boot tasks canceled"
)

// Scheduler manages concurrent task execution within a fixed-size worker pool,
// supporting pre-start boot tasks as well as one-shot, delayed, cron, fixed-rate, and fixed-delay tasks.
// Boot tasks ([Scheduler.ScheduleBootTask]) and recurring tasks (CRON, FIXED_RATE, FIXED_DELAY)
// must be registered before [Scheduler.Start] or [Scheduler.StartAsync] is called;
// [Scheduler.RunBootTasks] executes all registered boot tasks within the worker pool until completion
// before starting scheduled tasks, while one-shot [Scheduler.LaunchTask] calls are queued before start
// and executed immediately once started.
type Scheduler struct {
	workerLocal routine.ThreadLocal[bool]
	sem         chan struct{}
	stopCh      chan struct{}
	now         func() time.Time
	logger      atomic.Pointer[logger.Logger]
	pending     []func()
	bootTasks   []func() error
	wg          sync.WaitGroup
	mu          sync.Mutex
	poolSize    int
	booted      bool
	started     bool
	stopped     bool
	hasTasks    bool
}

// NewScheduler creates a new Scheduler with a fixed concurrency pool of poolSize.
// If poolSize is less than or equal to zero, [DefaultPoolSize] is used.
func NewScheduler(poolSize int) *Scheduler {
	if poolSize <= 0 {
		poolSize = DefaultPoolSize
	}
	return &Scheduler{
		workerLocal: routine.NewThreadLocal[bool](),
		sem:         make(chan struct{}, poolSize),
		stopCh:      make(chan struct{}),
		now:         time.Now,
		poolSize:    poolSize,
	}
}

// SetLogger sets the logger used to report panics recovered from scheduled tasks.
// If lg is nil, the scheduler falls back to [slog.Default].
func (this *Scheduler) SetLogger(lg *logger.Logger) {
	this.logger.Store(lg)
}

// PoolSize returns the fixed maximum number of tasks that can execute concurrently.
func (this *Scheduler) PoolSize() int {
	return this.poolSize
}

// HasTasks reports whether at least one task has been scheduled or launched on this scheduler.
func (this *Scheduler) HasTasks() bool {
	this.mu.Lock()
	defer this.mu.Unlock()
	return this.hasTasks
}

// IsStopped reports whether [Scheduler.Stop] has been called.
func (this *Scheduler) IsStopped() bool {
	return this.isStopped()
}

// InWorker reports whether the calling goroutine is currently executing a task in this scheduler.
func (this *Scheduler) InWorker() bool {
	return this.workerLocal.Get()
}

// ScheduleBootTask registers a one-shot boot task to be executed by [Scheduler.RunBootTasks]
// within the scheduler's fixed worker pool before [Scheduler.Start] or [Scheduler.StartAsync].
func (this *Scheduler) ScheduleBootTask(task func() error) error {
	if task == nil {
		return errors.New(errTaskNil)
	}
	this.mu.Lock()
	defer this.mu.Unlock()
	if this.stopped {
		return errors.New(errSchedulerStopped)
	}
	if this.started {
		return errors.New(errSchedulerStarted)
	}
	if this.booted {
		return errors.New(errBootTasksStarted)
	}
	this.bootTasks = append(this.bootTasks, task)
	return nil
}

// BootPanicError represents a panic recovered during boot task execution,
// retaining panic context while preserving access to any panicked error via [BootPanicError.Unwrap].
type BootPanicError struct {
	cause error
	value any
}

// Error implements the error interface.
func (this *BootPanicError) Error() string {
	if this.cause != nil {
		return fmt.Sprintf("boot task panicked: %v", this.cause)
	}
	return fmt.Sprintf("boot task panicked: %v", this.value)
}

// Unwrap returns the panicked error cause, or nil if the panic value did not implement error.
func (this *BootPanicError) Unwrap() error {
	return this.cause
}

// RunBootTasks executes all registered boot tasks concurrently within the scheduler's fixed worker pool
// and blocks until all started boot tasks complete.
// At most two cancellation channels may be supplied; omitted or nil channels disable external cancellation.
// If any supplied cancellation channel is closed, [Scheduler.Stop] is called, or any boot task returns a
// non-nil error or panics, remaining queued boot tasks are not started, in-flight boot tasks are waited on,
// and the first error is returned.
// Must be called before [Scheduler.Start] or [Scheduler.StartAsync].
func (this *Scheduler) RunBootTasks(cancelChs ...<-chan struct{}) error {
	if len(cancelChs) > 2 {
		return errors.New("at most two cancel channels are supported")
	}
	var cancel1, cancel2 <-chan struct{}
	if len(cancelChs) > 0 {
		cancel1 = cancelChs[0]
	}
	if len(cancelChs) > 1 {
		cancel2 = cancelChs[1]
	}

	this.mu.Lock()
	if this.stopped {
		this.mu.Unlock()
		return errors.New(errSchedulerStopped)
	}
	if this.started {
		this.mu.Unlock()
		return errors.New(errSchedulerStarted)
	}
	if this.booted {
		this.mu.Unlock()
		return errors.New(errBootTasksStarted)
	}
	this.booted = true
	tasks := this.bootTasks
	this.bootTasks = nil
	if len(tasks) == 0 {
		this.mu.Unlock()
		if isChanClosed(cancel1) || isChanClosed(cancel2) {
			return errors.New(errBootTasksCanceled)
		}
		return nil
	}
	this.wg.Add(len(tasks))
	this.mu.Unlock()

	abortCh := make(chan struct{})
	var abortOnce sync.Once
	abort := func() {
		abortOnce.Do(func() {
			close(abortCh)
		})
	}

	var errMu sync.Mutex
	var firstErr error
	recordErr := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		abort()
	}

	var bootWg sync.WaitGroup
	bootWg.Add(len(tasks))
	for _, task := range tasks {
		go func(fn func() error) {
			defer this.wg.Done()
			defer bootWg.Done()
			this.runBootTaskInPool(cancel1, cancel2, abortCh, fn, recordErr)
		}(task)
	}
	bootWg.Wait()

	if firstErr != nil {
		return firstErr
	}
	if this.isStopped() {
		return errors.New(errSchedulerStopped)
	}
	if isChanClosed(cancel1) || isChanClosed(cancel2) {
		return errors.New(errBootTasksCanceled)
	}
	return nil
}

// StartAsync transitions the scheduler to the started state and launches all queued tasks
// without blocking. Returns false if the scheduler has already been stopped.
func (this *Scheduler) StartAsync() bool {
	this.mu.Lock()
	defer this.mu.Unlock()
	if this.stopped {
		return false
	}
	if !this.started {
		this.started = true
		pending := this.pending
		this.pending = nil
		for _, fn := range pending {
			this.wg.Add(1)
			go func(taskFn func()) {
				defer this.wg.Done()
				taskFn()
			}(fn)
		}
	}
	return true
}

// Wait blocks until [Scheduler.Stop] is called and all active tasks have finished.
func (this *Scheduler) Wait() {
	<-this.stopCh
	this.wg.Wait()
}

// Start launches all queued tasks and blocks until [Scheduler.Stop] is called
// and all active tasks have finished. Calling Start on an already started scheduler
// waits until Stop completes. Calling Start after Stop returns immediately.
func (this *Scheduler) Start() {
	if !this.StartAsync() {
		return
	}
	this.Wait()
}

// Stop signals all scheduled and pending tasks to stop and waits for active tasks to finish
// without starting any new tasks (unless invoked from inside a scheduler worker, in which case
// it signals stop without waiting on its own completion). Calling Stop multiple times is safe and idempotent.
func (this *Scheduler) Stop() {
	this.mu.Lock()
	if !this.stopped {
		this.stopped = true
		this.pending = nil
		this.bootTasks = nil
		close(this.stopCh)
	}
	this.mu.Unlock()
	if !this.InWorker() {
		this.wg.Wait()
	}
}

// ScheduleCronTask schedules task according to a 6-field cron expression starting with seconds.
// An optional initialDelay ([time.ParseDuration] string) may be provided to wait before evaluating the schedule.
// Must be called before [Scheduler.Start] or [Scheduler.StartAsync].
func (this *Scheduler) ScheduleCronTask(task func(), expr string, initialDelay ...string) error {
	if task == nil {
		return errors.New(errTaskNil)
	}
	delay, err := parseOptionalInitialDelay(initialDelay...)
	if err != nil {
		return err
	}
	parsed, err := ParseCron(expr)
	if err != nil {
		return err
	}
	return this.enqueueScheduled(func() {
		this.runCron(task, parsed, delay)
	})
}

// ScheduleFixedRateTask schedules task to run repeatedly with rate ([time.ParseDuration] string)
// between two starts of the task. An optional initialDelay may be provided.
// Must be called before [Scheduler.Start] or [Scheduler.StartAsync].
func (this *Scheduler) ScheduleFixedRateTask(task func(), rate string, initialDelay ...string) error {
	if task == nil {
		return errors.New(errTaskNil)
	}
	delay, err := parseOptionalInitialDelay(initialDelay...)
	if err != nil {
		return err
	}
	interval, err := parsePositiveDuration(rate)
	if err != nil {
		return err
	}
	return this.enqueueScheduled(func() {
		this.runFixedRate(task, interval, delay)
	})
}

// ScheduleFixedDelayTask schedules task to run repeatedly with delay ([time.ParseDuration] string)
// between the end of one execution and the start of the next. An optional initialDelay may be provided.
// Must be called before [Scheduler.Start] or [Scheduler.StartAsync].
func (this *Scheduler) ScheduleFixedDelayTask(task func(), delay string, initialDelay ...string) error {
	if task == nil {
		return errors.New(errTaskNil)
	}
	initDelay, err := parseOptionalInitialDelay(initialDelay...)
	if err != nil {
		return err
	}
	waitDelay, err := parsePositiveDuration(delay)
	if err != nil {
		return err
	}
	return this.enqueueScheduled(func() {
		this.runFixedDelay(task, waitDelay, initDelay)
	})
}

// LaunchTask launches task once inside the scheduler's fixed worker pool.
// An optional initialDelay ([time.ParseDuration] string) may be provided to wait before launching the task.
func (this *Scheduler) LaunchTask(task func(), initialDelay ...string) error {
	if task == nil {
		return errors.New(errTaskNil)
	}
	delay, err := parseOptionalInitialDelay(initialDelay...)
	if err != nil {
		return err
	}
	return this.enqueueLaunch(func() {
		if !this.wait(delay) {
			return
		}
		this.runInPool(task)
	})
}

func (this *Scheduler) enqueueScheduled(fn func()) error {
	this.mu.Lock()
	defer this.mu.Unlock()
	if this.stopped {
		return errors.New(errSchedulerStopped)
	}
	if this.started {
		return errors.New(errSchedulerStarted)
	}
	this.hasTasks = true
	this.pending = append(this.pending, fn)
	return nil
}

func (this *Scheduler) enqueueLaunch(fn func()) error {
	this.mu.Lock()
	if this.stopped {
		this.mu.Unlock()
		return errors.New(errSchedulerStopped)
	}
	this.hasTasks = true
	if !this.started {
		this.pending = append(this.pending, fn)
		this.mu.Unlock()
		return nil
	}
	this.wg.Add(1)
	this.mu.Unlock()

	go func() {
		defer this.wg.Done()
		fn()
	}()
	return nil
}

func (this *Scheduler) runCron(task func(), expr *CronExpression, initialDelay time.Duration) {
	if !this.wait(initialDelay) {
		return
	}
	now := this.now()
	next := expr.Next(now)
	for {
		if !this.wait(next.Sub(now)) {
			return
		}
		if !this.runInPool(task) {
			return
		}
		now = this.now()
		after := now
		if next.After(after) {
			after = next
		}
		next = expr.Next(after)
	}
}

func (this *Scheduler) runFixedRate(task func(), interval, initialDelay time.Duration) {
	if !this.wait(initialDelay) {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if !this.runInPool(task) {
			return
		}
		select {
		case <-this.stopCh:
			return
		case <-ticker.C:
		}
	}
}

func (this *Scheduler) runFixedDelay(task func(), delay, initialDelay time.Duration) {
	if !this.wait(initialDelay) {
		return
	}
	for {
		if !this.runInPool(task) {
			return
		}
		if !this.wait(delay) {
			return
		}
	}
}

func (this *Scheduler) isStopped() bool {
	select {
	case <-this.stopCh:
		return true
	default:
		return false
	}
}

func (this *Scheduler) runInPool(task func()) bool {
	select {
	case <-this.stopCh:
		return false
	case this.sem <- struct{}{}:
	}
	defer func() { <-this.sem }()

	if this.isStopped() {
		return false
	}

	this.executeTask(task)
	return true
}

func (this *Scheduler) executeTask(task func()) {
	this.workerLocal.Set(true)
	defer this.workerLocal.Remove()
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			if lg := this.logger.Load(); lg != nil {
				lg.Error("Scheduled task panicked", "panic", r, "stack", stack)
				return
			}
			slog.Default().Error("Scheduled task panicked", "panic", r, "stack", stack)
		}
	}()
	task()
}

func (this *Scheduler) runBootTaskInPool(cancel1, cancel2, abortCh <-chan struct{}, task func() error, onErr func(error)) {
	select {
	case <-this.stopCh:
		return
	case <-cancel1:
		return
	case <-cancel2:
		return
	case <-abortCh:
		return
	case this.sem <- struct{}{}:
	}
	defer func() { <-this.sem }()

	if this.isStopped() || isChanClosed(cancel1) || isChanClosed(cancel2) || isChanClosed(abortCh) {
		return
	}

	if err := this.executeBootTask(task); err != nil {
		onErr(err)
	}
}

func isChanClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (this *Scheduler) executeBootTask(task func() error) (err error) {
	this.workerLocal.Set(true)
	defer this.workerLocal.Remove()
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			if lg := this.logger.Load(); lg != nil {
				lg.Error("Boot task panicked", "panic", r, "stack", stack)
			} else {
				slog.Default().Error("Boot task panicked", "panic", r, "stack", stack)
			}
			if panicErr, ok := r.(error); ok {
				err = &BootPanicError{cause: panicErr}
			} else {
				err = &BootPanicError{value: r}
			}
		}
	}()
	return task()
}

func (this *Scheduler) wait(d time.Duration) bool {
	if this.isStopped() {
		return false
	}
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-this.stopCh:
		return false
	case <-timer.C:
		return !this.isStopped()
	}
}

func parseOptionalInitialDelay(initialDelay ...string) (time.Duration, error) {
	if len(initialDelay) == 0 || initialDelay[0] == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(initialDelay[0])
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid initial delay duration: %s", initialDelay[0])
	}
	return d, nil
}

func parsePositiveDuration(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid positive duration: %s", raw)
	}
	return d, nil
}
