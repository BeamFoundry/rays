package container_test

import (
	"reflect"
	"sync"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type BeamConfiguration struct {
	Configuration
	Primary
	beam BeamWithValue
}

func (this *BeamConfiguration) BeamWithValue() *BeamWithValue {
	return &this.beam
}

// Will be excluded as it does not return a Pointer or Interface
func (this *BeamConfiguration) Value() string {
	return this.beam.GetValue()
}

// This will also be exluded as it's not a pointer to a struct
func (this *BeamConfiguration) ValuePointer() *string {
	return new(this.beam.GetValue())
}

func (this *BeamConfiguration) PostConstruct() Error {
	this.beam.SetValue("test")
	return nil
}

var _ = Describe("Register", func() {
	It("can register beam from a function", func() {
		AddBeamFor(&BeamConfiguration{})
		GetContainer().EnableScanning()
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beam := GetContainer().FindBeamsByAttributes(
			reflect.TypeFor[*BeamWithValue](),
			map[string]string{"Primary": "primary", "Qualifier": "beamWithValue"},
		)
		Expect(beam).To(HaveLen(1))
		instance := GetBeamDefaultInstance[*BeamWithValue]()
		Expect(instance.GetValue()).To(Equal("test"))
		instance = GetBeamScopedInstance[*BeamWithValue]()
		Expect(instance.GetValue()).To(Equal("test"))
	})
})

type BeanConfigurationWithInject struct {
	Configuration
	beam    *BeamWithValue `@:"Inject"`
	beamRef *BeamWithInject
}

func (this BeanConfigurationWithInject) New() *BeanConfigurationWithInject {
	return &this
}

func (this *BeanConfigurationWithInject) BeamRef() *BeamWithInject {
	Expect(this.beamRef).NotTo(BeNil())
	Expect(this.beam.GetValue()).To(Equal("registered"))
	return this.beamRef
}

func (this *BeanConfigurationWithInject) PostConstruct() Error {
	Expect(this.beam.GetValue()).To(Equal("test"))
	this.beamRef = (&BeamWithInject{}).WithBeam(this.beam)
	this.beam.SetValue("registered")
	return nil
}

type BeanWithFuncRef struct {
	Component
	beamRef *BeamWithInject `@:"Inject"`
}

func (this *BeanWithFuncRef) PostConstruct() Error {
	Expect(this.beamRef.GetBeam().GetValue()).To(Equal("registered"))
	return nil
}

var _ = Describe("Register", func() {
	It("can register bean with functions and parameters", func() {
		AddBeamFor(&BeanConfigurationWithInject{})
		AddBeamFor((&BeamWithValue{}).WithValue("test"))
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		instance := GetBeamDefaultInstance[*BeamWithInject]()
		Expect(instance.GetBeam().GetValue()).To(Equal("registered"))
	})

	It("can register bean with functions and parameters and inject it", func() {
		AddBeamFor(&BeanConfigurationWithInject{})
		AddBeamFor((&BeamWithValue{}).WithValue("test"))
		AddBeamFor(&BeanWithFuncRef{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		instance := GetBeamDefaultInstance[*BeanWithFuncRef]()
		Expect(instance.beamRef.GetBeam().GetValue()).To(Equal("registered"))
	})
})

type BeamInterfaceConfiguration struct {
	Configuration
}

func (this *BeamInterfaceConfiguration) Valuer(_ struct{ Primary }) TestValuer {
	return (&BeamWithValue{}).WithValue("test")
}

func (this *BeamInterfaceConfiguration) ValuerNil() TestValuer {
	return nil
}

var _ = Describe("Register with interface", func() {
	It("can register a struct as an interface", func() {
		AddBeamFor(&BeamInterfaceConfiguration{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		instance := GetBeamDefaultInstance[TestValuer]()
		Expect(instance.GetValue()).To(Equal("test"))
	})
})

type BeamScannedValue interface {
	ValueForScanned(value string)
}

type BeamScanned struct {
	Component
}

func (this *BeamScanned) ValueForScanned(_ string) {}

type BeamProviderScanned struct {
	TestingComponent
}

func (this *BeamProviderScanned) ValueForScanned(_ string) {}

func (this *BeamProviderScanned) ParentBeam(reflect.Type, InitializingContext) Beam {
	return nil
}

func (this *BeamProviderScanned) AdditionalBeams(Beam, InitializingContext) []Beam {
	return []Beam{}
}

type BeamIgnoreScan struct {
	TestingComponent
	IgnoreScanning
}

func (this *BeamIgnoreScan) ValueForScanned(_ string) {}

type BeamRepository struct {
	Repository
}

func (this *BeamRepository) ValueForScanned(_ string) {}

type BemController struct {
	Controller
}

func (this *BemController) ValueForScanned(_ string) {}

var _ = Describe("Scanning", func() {
	It("can register beam by scanning", func() {
		_, _ = any(&BeamProviderScanned{}).(Stereotype)
		GetContainer().SetScanFor(reflect.TypeFor[BeamScannedValue]())
		GetContainer().EnableScanning()
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		GetBeamDefaultInstance[*BeamScanned]()
		GetBeamDefaultInstance[*BeamRepository]()
		GetBeamDefaultInstance[*BemController]()
	})
	It("can ignore beam", func() {
		GetContainer().SetScanFor(reflect.TypeFor[TestingComponent]())
		GetContainer().EnableScanning()
		beams := GetContainer().FindBeams(reflect.TypeFor[*BeamIgnoreScan]())
		Expect(beams).To(BeEmpty())
	})
})

type BeamCompositeInject struct {
	beam *BeamWithValue `@:"Inject"`
}

func (this *BeamCompositeInject) PostConstruct(parent any) Error {
	switch p := parent.(type) {
	case *BeamComposite:
		p.value = "parent"
		return nil
	case *BeamCompositeError:
		return NewError("TestError", "TestError")
	case *BeamWithAnnotedCompositeError:
		return NewError("TestError", "TestError")
	default:
		return nil
	}
}

type BeamCompositeRegister struct{}

func (this *BeamCompositeRegister) BeamWithValue() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("beam")
}

type BeamComposite struct {
	Component
	BeamCompositeInject
	value string
}

type BeamCompositeError struct {
	Component
	BeamCompositeInject
}

//nolint:govet //Respecting formatting
type BeamCompositeConfiguration struct {
	Configuration
	BeamCompositeRegister
}

type BeamWithAnnotedComposite struct {
	Configuration
}

func (this *BeamWithAnnotedComposite) BeamWithValue() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("beam")
}

func (this *BeamWithAnnotedComposite) TestValuer(
	_ struct {
		BeamCompositeInject
	},
) TestValuer {
	return (&BeamWithValue{}).WithValue("beam")
}

type BeamWithAnnotedCompositeError struct {
	Configuration
}

func (this *BeamWithAnnotedCompositeError) BeamWithValue() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("beam")
}

func (this *BeamWithAnnotedCompositeError) TestValuer(
	_ struct {
		BeamCompositeInject
	},
) TestValuer {
	return (&BeamWithValue{}).WithValue("beam")
}

var _ = Describe("Composite Beam", func() {
	It("can refuse to handle an embedded struct if dependencies does not satisfy", func() {
		AddBeamFor(&BeamComposite{})
		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
	})
	It("can handle an embedded struct", func() {
		AddBeamFor(&BeamComposite{})
		AddBeamFor((&BeamWithValue{}).WithValue("beam"))
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beam := GetBeamDefaultInstance[*BeamComposite]()
		Expect(beam.beam.GetValue()).To(Equal("beam"))
		Expect(beam.value).To(Equal("parent"))
	})
	It("can handle an embedded struct in a Configuration", func() {
		AddBeamFor(&BeamCompositeConfiguration{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beam := GetBeamDefaultInstance[*BeamWithValue]()
		Expect(beam.GetValue()).To(Equal("beam"))
	})
	It("can handle an embedded struct in a Configuration annoted method", func() {
		AddBeamFor(&BeamWithAnnotedComposite{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beam := GetBeamDefaultInstance[*BeamWithValue]()
		Expect(beam.GetValue()).To(Equal("beam"))
	})
	It("can handle an embedded struct in a Configuration annoted method error", func() {
		AddBeamFor(&BeamWithAnnotedCompositeError{})
		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
	})
	It("can handle an embedded struct error", func() {
		AddBeamFor(&BeamCompositeError{})
		AddBeamFor((&BeamWithValue{}).WithValue("beam"))
		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
	})
})

type BeamWithRunner struct {
	Application
	ran bool
}

var _ BeamRunner = &BeamWithRunner{}

func (this *BeamWithRunner) Run(*sync.WaitGroup) {
	this.ran = true
}

type DerivedApplication interface {
	Application
	_DerivedApplication()
}

type BeamWithDerivedApplicationRunner struct {
	DerivedApplication
	IgnoreScanning
	ran bool
}

var _ BeamRunner = &BeamWithDerivedApplicationRunner{}

func (this *BeamWithDerivedApplicationRunner) Run(*sync.WaitGroup) {
	this.ran = true
}

type NonApplicationComponentRunner struct {
	Component
	IgnoreScanning
	ran bool
}

func (this *NonApplicationComponentRunner) Run(*sync.WaitGroup) {
	this.ran = true
}

type NonApplicationServiceRunner struct {
	Service
	IgnoreScanning
	ran bool
}

func (this *NonApplicationServiceRunner) Run(*sync.WaitGroup) {
	this.ran = true
}

type PlainNonApplicationRunner struct {
	ran bool
}

func (this *PlainNonApplicationRunner) Run(*sync.WaitGroup) {
	this.ran = true
}

type ApplicationWithoutRun struct {
	Application
	IgnoreScanning
	initialized bool
}

func (this *ApplicationWithoutRun) PostConstruct() Error {
	this.initialized = true
	return nil
}

type NonApplicationRunnable interface {
	Run(wg *sync.WaitGroup)
}

type CustomApplicationRunnable interface {
	Application
	Run(wg *sync.WaitGroup)
}

type RunnerFactoryConfiguration struct {
	Configuration
	IgnoreScanning
	appStruct         BeamWithRunner
	appIface          BeamWithDerivedApplicationRunner
	customAppIface    BeamWithRunner
	narrowIfaceBacked BeamWithRunner
	plainStruct       PlainNonApplicationRunner
}

func (this *RunnerFactoryConfiguration) ProvideAppStruct() *BeamWithRunner {
	return &this.appStruct
}

func (this *RunnerFactoryConfiguration) ProvideRunnerInterface() BeamRunner {
	return &this.appIface
}

func (this *RunnerFactoryConfiguration) ProvideCustomAppInterface() CustomApplicationRunnable {
	return &this.customAppIface
}

func (this *RunnerFactoryConfiguration) ProvideNarrowInterface() NonApplicationRunnable {
	return &this.narrowIfaceBacked
}

func (this *RunnerFactoryConfiguration) ProvidePlainStruct() *PlainNonApplicationRunner {
	return &this.plainStruct
}

type orderedPostConstructController struct {
	Controller
	IgnoreScanning
	events    *[]string
	destroyed bool
	shutDown  bool
}

func (this *orderedPostConstructController) PostConstruct() Error {
	*this.events = append(*this.events, "Controller")
	return nil
}

func (this *orderedPostConstructController) PreDestroy() Error {
	this.destroyed = true
	return nil
}

func (this *orderedPostConstructController) Shutdown() Error {
	this.shutDown = true
	return nil
}

type lateInitTaskBeam struct {
	Service
	IgnoreScanning
}

func (this *lateInitTaskBeam) Boot(_ struct{ InitializingTask }) {}

type lateRegisteringPostConstructBeam struct {
	Application
	IgnoreScanning
}

func (this *lateRegisteringPostConstructBeam) PostConstruct() Error {
	_, err := GetContainer().AddBeamFor(&lateInitTaskBeam{})
	return err
}

type failingPostConstructApplication struct {
	Application
	IgnoreScanning
	events   *[]string
	attempts int
}

func (this *failingPostConstructApplication) PostConstruct() Error {
	this.attempts++
	*this.events = append(*this.events, "FailingApplication")
	return NewError("AppPostConstructError", "application PostConstruct failed")
}

type orderedPostConstructApplication struct {
	Application
	IgnoreScanning
	events *[]string
}

func (this *orderedPostConstructApplication) PostConstruct() Error {
	*this.events = append(*this.events, "Application")
	return nil
}

type orderedPostConstructCustomStereotype struct {
	TestingComponent
	IgnoreScanning
	events *[]string
}

func (this *orderedPostConstructCustomStereotype) PostConstruct() Error {
	*this.events = append(*this.events, "Stereotype")
	return nil
}

var _ = Describe("Beam With Runner", func() {
	It("runs Application Beams implementing BeamRunner", func() {
		app := &BeamWithRunner{}
		AddBeamFor(app)
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		GetContainer().Run()
		Expect(app.ran).To(BeTrue())
	})

	It("runs Beams embedding a Stereotype derived from Application", func() {
		derived := &BeamWithDerivedApplicationRunner{}
		AddBeamFor(derived)
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		GetContainer().Run()
		Expect(derived.ran).To(BeTrue())
	})

	It("ignores non-Application Beams that define a Run method", func() {
		runnerType := reflect.TypeFor[BeamRunner]()
		Expect(reflect.TypeFor[*NonApplicationComponentRunner]().Implements(runnerType)).To(BeFalse())
		Expect(reflect.TypeFor[*NonApplicationServiceRunner]().Implements(runnerType)).To(BeFalse())
		Expect(reflect.TypeFor[*PlainNonApplicationRunner]().Implements(runnerType)).To(BeFalse())

		comp := &NonApplicationComponentRunner{}
		svc := &NonApplicationServiceRunner{}
		AddBeamFor(comp)
		AddBeamFor(svc)
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		Expect(GetContainer().FindBeams(runnerType)).To(BeEmpty())

		GetContainer().Run()
		Expect(comp.ran).To(BeFalse())
		Expect(svc.ran).To(BeFalse())
	})

	It("runs Application and BeamRunner child beams from Configuration while skipping plain structs and narrow interfaces without Application", func() {
		AddBeamFor(&RunnerFactoryConfiguration{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		cfg := GetBeamDefaultInstance[*RunnerFactoryConfiguration]()
		GetContainer().Run()
		Expect(cfg.appStruct.ran).To(BeTrue())
		Expect(cfg.appIface.ran).To(BeTrue())
		Expect(cfg.customAppIface.ran).To(BeTrue())
		Expect(cfg.narrowIfaceBacked.ran).To(BeFalse())
		Expect(cfg.plainStruct.ran).To(BeFalse())
	})

	It("initializes Application Beams without Run cleanly and in documented stereotype order", func() {
		var events []string
		appNoRun := &ApplicationWithoutRun{}
		ctrl := &orderedPostConstructController{events: &events}
		appOrdered := &orderedPostConstructApplication{events: &events}
		custom := &orderedPostConstructCustomStereotype{events: &events}

		AddBeamFor(custom)
		AddBeamFor(appOrdered)
		AddBeamFor(ctrl)
		AddBeamFor(appNoRun)
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		Expect(appNoRun.initialized).To(BeTrue())
		Expect(events).To(Equal([]string{"Controller", "Application", "Stereotype"}))

		GetContainer().Run()
	})

	It("fails Initialize immediately on PostConstruct error without replaying hooks or triggering teardown", func() {
		var events []string
		ctrl := &orderedPostConstructController{events: &events}
		failingApp := &failingPostConstructApplication{events: &events}
		custom := &orderedPostConstructCustomStereotype{events: &events}

		AddBeamFor(custom)
		AddBeamFor(failingApp)
		AddBeamFor(ctrl)

		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AppPostConstructError"))
		Expect(failingApp.attempts).To(Equal(1))
		Expect(events).To(Equal([]string{"Controller", "FailingApplication"}))
		Expect(ctrl.destroyed).To(BeFalse())
		Expect(ctrl.shutDown).To(BeFalse())
	})

	It("returns InitializationError if a PostConstruct hook registers a new beam late instead of panicking during scheduler discovery", func() {
		AddBeamFor(&lateRegisteringPostConstructBeam{})

		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InitializationError"))
	})
})
