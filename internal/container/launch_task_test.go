package container_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BeamFoundry/rays/internal/container"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type launchDep struct {
	Component
	IgnoreScanning
	label string
}

type launchService struct {
	Service
	IgnoreScanning
	injected      atomic.Value
	bothActive    chan struct{}
	postDoneAt    atomic.Int64
	firstBootAt   atomic.Int64
	allBootDoneAt atomic.Int64
	schedStartAt  atomic.Int64
	barrierOnce   sync.Once
	activeBoot    atomic.Int32
	maxConcurrent atomic.Int32
	voidRan       atomic.Bool
	errNilRan     atomic.Bool
	raysNilRan    atomic.Bool
	typedNilRan   atomic.Bool
	ptrStructRan  atomic.Bool
	scheduledRan  atomic.Bool
}

func (this *launchService) releaseBarrier() {
	this.barrierOnce.Do(func() {
		close(this.bothActive)
	})
}

func (this *launchService) PostConstruct() Error {
	this.postDoneAt.Store(time.Now().UnixNano())
	return nil
}

func (this *launchService) trackConcurrency() {
	this.firstBootAt.CompareAndSwap(0, time.Now().UnixNano())
	cur := this.activeBoot.Add(1)
	for {
		prev := this.maxConcurrent.Load()
		if cur <= prev || this.maxConcurrent.CompareAndSwap(prev, cur) {
			break
		}
	}
	if cur >= 2 {
		this.releaseBarrier()
	}
	<-this.bothActive
	this.allBootDoneAt.Store(time.Now().UnixNano())
	this.activeBoot.Add(-1)
}

func (this *launchService) VoidBoot(
	args struct {
		InitializingTask
		dep *launchDep `@:"Inject"`
	},
) {
	this.trackConcurrency()
	this.injected.Store(args.dep.label)
	this.voidRan.Store(true)
}

func (this *launchService) ErrNilBoot(
	_ struct {
		InitializingTask
	},
) error {
	this.trackConcurrency()
	this.errNilRan.Store(true)
	return nil
}

func (this *launchService) RaysErrNilBoot(
	_ struct {
		InitializingTask
	},
) Error {
	this.trackConcurrency()
	this.raysNilRan.Store(true)
	return nil
}

func (this *launchService) TypedNilBoot(
	_ struct {
		InitializingTask
	},
) *DefaultError {
	this.trackConcurrency()
	this.typedNilRan.Store(true)
	return nil
}

func (this *launchService) PtrStructBoot(
	_ *struct {
		InitializingTask
	},
) {
	this.trackConcurrency()
	this.ptrStructRan.Store(true)
}

func (this *launchService) ScheduledAfterBoot(
	_ struct {
		ScheduledTask
	},
) {
	this.schedStartAt.Store(time.Now().UnixNano())
	this.scheduledRan.Store(true)
}

type launchOrderRunner struct {
	Application
	IgnoreScanning
	startedAt atomic.Int64
	ran       atomic.Bool
}

func (this *launchOrderRunner) Run(wg *sync.WaitGroup) {
	this.startedAt.Store(time.Now().UnixNano())
	this.ran.Store(true)
	wg.Go(func() {})
}

type launchOnlyBeam struct {
	Service
	IgnoreScanning
	ran       atomic.Bool
	schedRan  atomic.Bool
	destroyed atomic.Bool
	shutDown  atomic.Bool
}

func (this *launchOnlyBeam) Boot(
	_ struct {
		InitializingTask
	},
) {
	this.ran.Store(true)
}

func (this *launchOnlyBeam) Periodic(
	_ struct {
		ScheduledTask
	},
) {
	this.schedRan.Store(true)
}

func (this *launchOnlyBeam) PreDestroy() Error {
	this.destroyed.Store(true)
	return nil
}

func (this *launchOnlyBeam) Shutdown() Error {
	this.shutDown.Store(true)
	return nil
}

type launchOnlyNoSchedBeam struct {
	Service
	IgnoreScanning
	ran       atomic.Bool
	destroyed atomic.Bool
	shutDown  atomic.Bool
}

func (this *launchOnlyNoSchedBeam) Boot(
	_ struct {
		InitializingTask
	},
) {
	this.ran.Store(true)
}

func (this *launchOnlyNoSchedBeam) PreDestroy() Error {
	this.destroyed.Store(true)
	return nil
}

func (this *launchOnlyNoSchedBeam) Shutdown() Error {
	this.shutDown.Store(true)
	return nil
}

type launchPrototypeBeam struct {
	Component
	Prototype
	IgnoreScanning
	ran atomic.Bool
}

func (this *launchPrototypeBeam) Boot(
	_ struct {
		InitializingTask
	},
) {
	this.ran.Store(true)
}

type launchNonStereotypeBeam struct {
	ran atomic.Bool
}

func (this *launchNonStereotypeBeam) Boot(
	_ struct {
		InitializingTask
	},
) {
	this.ran.Store(true)
}

type launchChildConfig struct {
	Configuration
	IgnoreScanning
}

func (this *launchChildConfig) ProvideChild() *launchOnlyNoSchedBeam {
	return &launchOnlyNoSchedBeam{}
}

type taggedLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *taggedLaunchBeam) BadBoot(
	_ struct {
		InitializingTask `InitialDelay:"10ms"`
	},
) {
}

type bothAnnotationsBeam struct {
	Service
	IgnoreScanning
}

func (this *bothAnnotationsBeam) BadBoot(
	_ struct {
		ScheduledTask
		InitializingTask
	},
) {
}

type invalidReturnLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *invalidReturnLaunchBeam) BadBoot(
	_ struct {
		InitializingTask
	},
) int {
	return 1
}

type multiReturnLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *multiReturnLaunchBeam) BadBoot(
	_ struct {
		InitializingTask
	},
) (int, error) {
	return 0, nil
}

type invalidInjectLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *invalidInjectLaunchBeam) BadBoot(
	_ struct {
		InitializingTask
		missing *missingDep `@:"Inject"`
	},
) {
}

type stopSchedulerInPostConstructBeam struct {
	Service
	IgnoreScanning
}

func (this *stopSchedulerInPostConstructBeam) PostConstruct() Error {
	container.GetContainer().Scheduler().Stop()
	return nil
}

func (this *stopSchedulerInPostConstructBeam) Boot(
	_ struct {
		InitializingTask
	},
) {
}

type failingRaysErrLaunchBeam struct {
	Service
	IgnoreScanning
	destroyed atomic.Bool
	shutDown  atomic.Bool
	schedRan  atomic.Bool
}

func (this *failingRaysErrLaunchBeam) FailBoot(
	_ struct {
		InitializingTask
	},
) Error {
	return NewError("MigrationError", "schema migration failed")
}

func (this *failingRaysErrLaunchBeam) ShouldNotRunScheduled(
	_ struct {
		ScheduledTask
	},
) {
	this.schedRan.Store(true)
}

func (this *failingRaysErrLaunchBeam) PreDestroy() Error {
	this.destroyed.Store(true)
	return nil
}

func (this *failingRaysErrLaunchBeam) Shutdown() Error {
	this.shutDown.Store(true)
	return nil
}

type failingStdErrLaunchBeam struct {
	Service
	IgnoreScanning
	destroyed atomic.Bool
}

func (this *failingStdErrLaunchBeam) FailBoot(
	_ struct {
		InitializingTask
	},
) error {
	return errors.New("std migration failure")
}

func (this *failingStdErrLaunchBeam) PreDestroy() Error {
	this.destroyed.Store(true)
	return nil
}

type panickingLaunchBeam struct {
	Service
	IgnoreScanning
	destroyed atomic.Bool
}

func (this *panickingLaunchBeam) PanicBoot(
	_ struct {
		InitializingTask
	},
) {
	panic("migration boom")
}

func (this *panickingLaunchBeam) PreDestroy() Error {
	this.destroyed.Store(true)
	return nil
}

type blockingLaunchBeam struct {
	Service
	IgnoreScanning
	started      chan struct{}
	release      chan struct{}
	startedOnce  sync.Once
	startedCount atomic.Int32
	destroyed    atomic.Bool
	shutDown     atomic.Bool
}

func (this *blockingLaunchBeam) runBlocked() {
	this.startedCount.Add(1)
	this.startedOnce.Do(func() {
		close(this.started)
	})
	<-this.release
}

func (this *blockingLaunchBeam) FirstBoot(
	_ struct {
		InitializingTask
	},
) {
	this.runBlocked()
}

func (this *blockingLaunchBeam) SecondBoot(
	_ struct {
		InitializingTask
	},
) {
	this.runBlocked()
}

func (this *blockingLaunchBeam) PreDestroy() Error {
	this.destroyed.Store(true)
	return nil
}

func (this *blockingLaunchBeam) Shutdown() Error {
	this.shutDown.Store(true)
	return nil
}

var _ = Describe("Container InitializingTask", func() {
	It("runs all InitializingTask methods within the scheduler pool during Initialize before ScheduledTask tasks and BeamRunners", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{"pool": 2}, "rays.scheduler")).NotTo(HaveOccurred())

		dep := &launchDep{label: "launch-injected"}
		svc := &launchService{bothActive: make(chan struct{})}
		defer svc.releaseBarrier()
		runner := &launchOrderRunner{}
		proto := &launchPrototypeBeam{}
		plain := &launchNonStereotypeBeam{}
		childCfg := &launchChildConfig{}

		_, err := GetContainer().AddBeamFor(dep)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(svc)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(proto)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(plain)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(childCfg)
		Expect(err).NotTo(HaveOccurred())

		initErrCh := make(chan Error, 1)
		initDone := make(chan struct{})
		go func() {
			defer close(initDone)
			initErrCh <- GetContainer().Initialize()
		}()
		defer func() {
			svc.releaseBarrier()
			<-initDone
		}()

		var initErr Error
		Eventually(initErrCh, time.Second).Should(Receive(&initErr))
		Expect(initErr).NotTo(HaveOccurred())

		// All InitializingTasks have already completed at the end of Initialize(), after PostConstruct.
		Expect(svc.voidRan.Load()).To(BeTrue())
		Expect(svc.errNilRan.Load()).To(BeTrue())
		Expect(svc.raysNilRan.Load()).To(BeTrue())
		Expect(svc.typedNilRan.Load()).To(BeTrue())
		Expect(svc.ptrStructRan.Load()).To(BeTrue())
		Expect(svc.injected.Load()).To(Equal("launch-injected"))
		Expect(svc.maxConcurrent.Load()).To(BeNumerically("<=", int32(2)))
		Expect(svc.maxConcurrent.Load()).To(Equal(int32(2)))
		Expect(svc.firstBootAt.Load()).To(BeNumerically(">=", svc.postDoneAt.Load()))

		// ScheduledTask tasks and BeamRunners must NOT have started during Initialize().
		Expect(svc.scheduledRan.Load()).To(BeFalse())
		Expect(runner.ran.Load()).To(BeFalse())

		// Prototype, non-stereotype, and child beams must be skipped.
		Expect(proto.ran.Load()).To(BeFalse())
		Expect(plain.ran.Load()).To(BeFalse())

		runDone := make(chan struct{})
		go func() {
			GetContainer().Run()
			close(runDone)
		}()

		Eventually(svc.scheduledRan.Load, 2*time.Second, 5*time.Millisecond).Should(BeTrue())
		Eventually(runner.ran.Load, 2*time.Second, 5*time.Millisecond).Should(BeTrue())

		Expect(svc.schedStartAt.Load()).To(BeNumerically(">=", svc.allBootDoneAt.Load()))
		Expect(runner.startedAt.Load()).To(BeNumerically(">=", svc.allBootDoneAt.Load()))

		Expect(GetContainer().Shutdown()).NotTo(HaveOccurred())
		Eventually(runDone, time.Second).Should(BeClosed())
	})

	It("exits Run cleanly when only InitializingTasks exist and there are no ScheduledTask tasks or BeamRunners", func() {
		beam := &launchOnlyNoSchedBeam{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(beam.ran.Load()).To(BeTrue())

		GetContainer().Run()
		Expect(beam.destroyed.Load()).To(BeTrue())
		Expect(beam.shutDown.Load()).To(BeTrue())
	})

	It("supports Kubernetes Job mode (rays.scheduler.init.exitAfter=true): runs InitializingTasks in Initialize and returns immediately from Run with teardown", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{
			"enabled": true,
			"init": map[string]any{
				"enabled":   true,
				"exitAfter": true,
			},
		}, "rays.scheduler")).NotTo(HaveOccurred())

		beam := &launchOnlyBeam{}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(beam.ran.Load()).To(BeTrue())

		GetContainer().Run()
		Expect(beam.schedRan.Load()).To(BeFalse())
		Expect(runner.ran.Load()).To(BeFalse())
		Expect(beam.destroyed.Load()).To(BeTrue())
		Expect(beam.shutDown.Load()).To(BeTrue())
	})

	It("supports Kubernetes StatefulSet non-leader mode (init.enabled=false, scheduler.enabled=false): skips InitializingTasks and ScheduledTask tasks while running BeamRunners", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{
			"enabled": false,
			"init": map[string]any{
				"enabled":   false,
				"exitAfter": false,
			},
		}, "rays.scheduler")).NotTo(HaveOccurred())

		beam := &launchOnlyBeam{}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(beam.ran.Load()).To(BeFalse())

		GetContainer().Run()
		Expect(beam.ran.Load()).To(BeFalse())
		Expect(beam.schedRan.Load()).To(BeFalse())
		Expect(runner.ran.Load()).To(BeTrue())
		Expect(beam.destroyed.Load()).To(BeTrue())
		Expect(beam.shutDown.Load()).To(BeTrue())
	})

	It("supports Kubernetes StatefulSet leader mode (init.enabled=false, scheduler.enabled=true): skips InitializingTasks while running ScheduledTask tasks and BeamRunners", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{
			"enabled": true,
			"init": map[string]any{
				"enabled":   false,
				"exitAfter": false,
			},
		}, "rays.scheduler")).NotTo(HaveOccurred())

		beam := &launchOnlyBeam{}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(beam.ran.Load()).To(BeFalse())

		runDone := make(chan struct{})
		go func() {
			GetContainer().Run()
			close(runDone)
		}()

		Eventually(beam.schedRan.Load, time.Second, 5*time.Millisecond).Should(BeTrue())
		Eventually(runner.ran.Load, time.Second, 5*time.Millisecond).Should(BeTrue())
		Expect(beam.ran.Load()).To(BeFalse())

		Expect(GetContainer().Shutdown()).NotTo(HaveOccurred())
		Eventually(runDone, time.Second).Should(BeClosed())
	})

	It("rejects struct tags on InitializingTask during Initialize even when init tasks are disabled", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{
			"init": map[string]any{"enabled": false},
		}, "rays.scheduler")).NotTo(HaveOccurred())

		_, err := GetContainer().AddBeamFor(&taggedLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).To(HaveOccurred())
	})

	It("rejects methods declaring both ScheduledTask and InitializingTask during Initialize", func() {
		_, err := GetContainer().AddBeamFor(&bothAnnotationsBeam{})
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).To(HaveOccurred())
	})

	It("rejects InitializingTask methods with unsupported return types during Initialize", func() {
		_, err := GetContainer().AddBeamFor(&invalidReturnLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).To(HaveOccurred())
	})

	It("rejects InitializingTask methods with multiple return values during Initialize", func() {
		_, err := GetContainer().AddBeamFor(&multiReturnLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).To(HaveOccurred())
	})

	It("returns an error when InitializingTask anonymous struct injection fails during Initialize", func() {
		_, err := GetContainer().AddBeamFor(&invalidInjectLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).To(HaveOccurred())
	})

	It("returns an error during Initialize if the scheduler is stopped before registering InitializingTasks", func() {
		_, err := GetContainer().AddBeamFor(&stopSchedulerInPostConstructBeam{})
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().Initialize()).To(HaveOccurred())
	})

	It("fails Initialize with teardown and prevents Run when an InitializingTask returns lang.Error", func() {
		failing := &failingRaysErrLaunchBeam{}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(failing)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		initErr := GetContainer().Initialize()
		Expect(initErr).To(HaveOccurred())
		Expect(initErr.Name()).To(Equal("MigrationError"))
		Expect(failing.destroyed.Load()).To(BeTrue())
		Expect(failing.shutDown.Load()).To(BeTrue())

		// Run() must abort because Initialize() failed.
		GetContainer().Run()
		Expect(failing.schedRan.Load()).To(BeFalse())
		Expect(runner.ran.Load()).To(BeFalse())
	})

	It("fails Initialize with teardown when an InitializingTask returns a standard error", func() {
		failing := &failingStdErrLaunchBeam{}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(failing)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).To(HaveOccurred())
		Expect(failing.destroyed.Load()).To(BeTrue())

		GetContainer().Run()
		Expect(runner.ran.Load()).To(BeFalse())
	})

	It("fails Initialize with teardown when an InitializingTask panics", func() {
		panicking := &panickingLaunchBeam{}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(panicking)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).To(HaveOccurred())
		Expect(panicking.destroyed.Load()).To(BeTrue())

		GetContainer().Run()
		Expect(runner.ran.Load()).To(BeFalse())
	})

	It("rejects whitespace-only struct tags on InitializingTask and runs single-owner teardown on registration failure", func() {
		teardownCount := &countingTeardownBeam{}
		_, err := GetContainer().AddBeamFor(teardownCount)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(&whitespaceTaggedLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())

		initErr := GetContainer().Initialize()
		Expect(initErr).To(HaveOccurred())
		Expect(teardownCount.preDestroyCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.shutdownCount.Load()).To(Equal(int32(1)))

		// Subsequent Shutdown reuses recorded teardown result without rerunning hooks.
		Expect(GetContainer().Shutdown()).NotTo(HaveOccurred())
		Expect(teardownCount.preDestroyCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.shutdownCount.Load()).To(Equal(int32(1)))
	})

	It("fails Initialize when InitializingTask returns a non-nil error or Error interface holding a typed-nil pointer", func() {
		_, err := GetContainer().AddBeamFor(&typedNilStdErrIfaceLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		initErr := GetContainer().Initialize()
		Expect(initErr).To(HaveOccurred())
		Expect(initErr.Name()).To(Equal("InitializingTaskError"))

		GetContainer().Reset()

		_, err = GetContainer().AddBeamFor(&typedNilRaysErrIfaceLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		initErr = GetContainer().Initialize()
		Expect(initErr).To(HaveOccurred())
		Expect(initErr.Name()).To(Equal("InitializingTaskError"))
	})

	It("allows an InitializingTask to call Container.Shutdown during Initialize without deadlocking and runs single-owner teardown", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{"pool": 1}, "rays.scheduler")).NotTo(HaveOccurred())

		beam := &selfShutdownInitLaunchBeam{}
		teardownCount := &countingTeardownBeam{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(teardownCount)
		Expect(err).NotTo(HaveOccurred())

		initErr := GetContainer().Initialize()
		Expect(initErr).To(HaveOccurred())
		Expect(beam.shutdownErr).NotTo(HaveOccurred())
		Expect(beam.ranCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.preDestroyCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.shutdownCount.Load()).To(Equal(int32(1)))

		// Subsequent Shutdown must not rerun teardown hooks.
		Expect(GetContainer().Shutdown()).NotTo(HaveOccurred())
		Expect(teardownCount.preDestroyCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.shutdownCount.Load()).To(Equal(int32(1)))
	})

	It("cancels remaining InitializingTasks and runs single-owner teardown when external Shutdown is called during Initialize", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{"pool": 1}, "rays.scheduler")).NotTo(HaveOccurred())

		beam := &blockingLaunchBeam{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		teardownCount := &countingTeardownBeam{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(teardownCount)
		Expect(err).NotTo(HaveOccurred())

		var releaseOnce sync.Once
		release := func() {
			releaseOnce.Do(func() {
				close(beam.release)
			})
		}

		initErrCh := make(chan Error, 1)
		initDone := make(chan struct{})
		go func() {
			defer close(initDone)
			initErrCh <- GetContainer().Initialize()
		}()
		defer func() {
			release()
			<-initDone
		}()

		Eventually(beam.started, time.Second).Should(BeClosed())

		shutdownErrCh := make(chan Error, 1)
		go func() {
			shutdownErrCh <- GetContainer().Shutdown()
		}()

		Eventually(func() bool {
			return container.IsBootCanceled(container.GetContainer())
		}, time.Second, time.Millisecond).Should(BeTrue())
		release()

		var initErr, shutdownErr Error
		Eventually(initErrCh, time.Second).Should(Receive(&initErr))
		Eventually(shutdownErrCh, time.Second).Should(Receive(&shutdownErr))
		Expect(initErr).To(HaveOccurred())
		Expect(shutdownErr).NotTo(HaveOccurred())
		Expect(beam.startedCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.preDestroyCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.shutdownCount.Load()).To(Equal(int32(1)))
	})

	It("skips InitializingTask and ScheduledTask dependency injection when disabled while still validating annotations", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{
			"enabled": false,
			"init":    map[string]any{"enabled": false},
		}, "rays.scheduler")).NotTo(HaveOccurred())

		_, err := GetContainer().AddBeamFor(&invalidInjectLaunchBeam{})
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(&invalidInjectScheduledBeam{})
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).To(Succeed())
	})

	It("ignores Container.Reset invoked from inside an InitializingTask worker without deadlocking", func() {
		beam := &resetInLaunchTaskBeam{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())

		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(beam.ran.Load()).To(BeTrue())
	})

	It("aborts InitializingTask execution in Initialize when Shutdown was already invoked before boot tasks start", func() {
		teardownCount := &countingTeardownBeam{}
		beam := &shutdownInPostConstructLaunchBeam{}
		_, err := GetContainer().AddBeamFor(teardownCount)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())

		initErr := GetContainer().Initialize()
		Expect(initErr).To(HaveOccurred())
		Expect(teardownCount.preDestroyCount.Load()).To(Equal(int32(1)))
		Expect(teardownCount.shutdownCount.Load()).To(Equal(int32(1)))
	})

	It("cancels remaining InitializingTasks, runs cleanup, and fails Initialize on OS signal during InitializingTask", func() {
		sigCtx, cancelSig := context.WithCancel(context.Background())
		restore := container.SetNotifySignalContext(func(_ context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
			return sigCtx, cancelSig
		})
		defer restore()

		Expect(GetContainer().LoadConfigAt(map[string]any{"pool": 1}, "rays.scheduler")).NotTo(HaveOccurred())

		beam := &blockingLaunchBeam{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		runner := &launchOrderRunner{}
		_, err := GetContainer().AddBeamFor(beam)
		Expect(err).NotTo(HaveOccurred())
		_, err = GetContainer().AddBeamFor(runner)
		Expect(err).NotTo(HaveOccurred())

		var releaseOnce sync.Once
		release := func() {
			releaseOnce.Do(func() {
				close(beam.release)
			})
		}

		initErrCh := make(chan Error, 1)
		initDone := make(chan struct{})
		go func() {
			defer close(initDone)
			initErrCh <- GetContainer().Initialize()
		}()
		defer func() {
			cancelSig()
			release()
			<-initDone
		}()

		Eventually(beam.started, time.Second).Should(BeClosed())
		cancelSig()
		release()

		var initErr Error
		Eventually(initErrCh, time.Second).Should(Receive(&initErr))
		Expect(initErr).To(HaveOccurred())
		Expect(beam.startedCount.Load()).To(Equal(int32(1)))
		Expect(beam.destroyed.Load()).To(BeTrue())
		Expect(beam.shutDown.Load()).To(BeTrue())

		GetContainer().Run()
		Expect(runner.ran.Load()).To(BeFalse())
	})
})

type whitespaceTaggedLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *whitespaceTaggedLaunchBeam) BadBoot(
	_ struct {
		InitializingTask `   `
	},
) {
}

type countingTeardownBeam struct {
	Component
	IgnoreScanning
	preDestroyCount atomic.Int32
	shutdownCount   atomic.Int32
}

func (this *countingTeardownBeam) PreDestroy() Error {
	this.preDestroyCount.Add(1)
	return nil
}

func (this *countingTeardownBeam) Shutdown() Error {
	this.shutdownCount.Add(1)
	return nil
}

type customStdErr struct{}

func (this *customStdErr) Error() string {
	return "custom std error"
}

type typedNilStdErrIfaceLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *typedNilStdErrIfaceLaunchBeam) Boot(
	_ struct {
		InitializingTask
	},
) error {
	var err *customStdErr
	return err
}

type typedNilRaysErrIfaceLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *typedNilRaysErrIfaceLaunchBeam) Boot(
	_ struct {
		InitializingTask
	},
) Error {
	var err *DefaultError
	return err
}

type selfShutdownInitLaunchBeam struct {
	Service
	IgnoreScanning
	shutdownErr Error
	ranCount    atomic.Int32
}

func (this *selfShutdownInitLaunchBeam) FirstBoot(
	_ struct {
		InitializingTask
	},
) {
	this.ranCount.Add(1)
	this.shutdownErr = GetContainer().Shutdown()
}

func (this *selfShutdownInitLaunchBeam) SecondBoot(
	_ struct {
		InitializingTask
	},
) {
	this.ranCount.Add(1)
	this.shutdownErr = GetContainer().Shutdown()
}

type shutdownInPostConstructLaunchBeam struct {
	Service
	IgnoreScanning
}

func (this *shutdownInPostConstructLaunchBeam) PostConstruct() Error {
	return GetContainer().Shutdown()
}

type resetInLaunchTaskBeam struct {
	Service
	IgnoreScanning
	ran atomic.Bool
}

func (this *resetInLaunchTaskBeam) Boot(
	_ struct {
		InitializingTask
	},
) {
	GetContainer().Reset()
	this.ran.Store(true)
}
