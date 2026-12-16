package container_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
)

type (
	FiberServer interface {
		Server
		_FiberServer()
	}
	EchoServer interface {
		Server
		_EchoServer()
	}
	SecurityRule interface {
		RuleName() string
	}
)

type FiberServerEvaluator struct {
	FiberServer
}

type EchoServerEvaluator struct {
	EchoServer
}

var (
	_, _ = any(&FiberServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&EchoServerEvaluator{}).(DerivedBeamAttributeEvaluator)
)

func (this *FiberServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[FiberServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *FiberServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "rays.fiber." + beam.Attributes()["FiberServer"], nil
}

func (this *EchoServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[EchoServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *EchoServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "rays.echo." + beam.Attributes()["EchoServer"], nil
}

type FiberPrimaryRule struct {
	Component
	IgnoreScanning
	FiberServer
}

func (this *FiberPrimaryRule) RuleName() string { return "fiber-primary" }

type FiberAdminRule struct {
	Component
	IgnoreScanning
	FiberServer `Name:"admin"`
}

func (this *FiberAdminRule) RuleName() string { return "fiber-admin" }

type EchoPrimaryRule struct {
	Component
	IgnoreScanning
	EchoServer `Name:"primary"`
}

func (this *EchoPrimaryRule) RuleName() string { return "echo-primary" }

type GenericServerRule struct {
	Component
	IgnoreScanning
	Server `Name:"shared"`
}

func (this *GenericServerRule) RuleName() string { return "generic-shared" }

type SecurityConsumer struct {
	Component
	IgnoreScanning
	byServer      map[string][]SecurityRule `@:"Inject{GroupBy=Server}"`
	byFiberServer map[string][]SecurityRule `@:"Inject{GroupBy=FiberServer}"`
	byEchoServer  map[string][]SecurityRule `@:"Inject{GroupBy=EchoServer}"`
}

var _ = Describe("Attribuer", func() {
	It("can define attributes", func() {
		type PrimaryBeam struct {
			Component
			Primary
		}

		AddBeamFor(&PrimaryBeam{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		beam := GetBeam[*PrimaryBeam]()
		attributes := beam.Attributes()

		Expect(attributes).To(HaveKey("Primary"))
	})

	It("can reject invalid tag attribute", func() {
		type BeamConfigurationWrongQualifierTag struct {
			Component
			Qualifier
		}

		AddBeamFor(&BeamConfigurationWrongQualifierTag{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		beam := GetBeam[*BeamConfigurationWrongQualifierTag]()
		Expect(beam.Attributes()["Qualifier"]).To(Equal("beamConfigurationWrongQualifierTag"))
	})

	It("isolates derived FiberServer and EchoServer attributes while exposing specialized Server keys", func() {
		AddBeamFor(&FiberPrimaryRule{})
		AddBeamFor(&FiberAdminRule{})
		AddBeamFor(&EchoPrimaryRule{})
		AddBeamFor(&GenericServerRule{})
		AddBeamFor(&SecurityConsumer{})

		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		consumer := GetBeamDefaultInstance[*SecurityConsumer]()
		Expect(consumer.byServer).To(HaveLen(4))
		Expect(consumer.byServer["rays.fiber.primary"]).To(HaveLen(1))
		Expect(consumer.byServer["rays.fiber.primary"][0].RuleName()).To(Equal("fiber-primary"))
		Expect(consumer.byServer["rays.fiber.admin"]).To(HaveLen(1))
		Expect(consumer.byServer["rays.fiber.admin"][0].RuleName()).To(Equal("fiber-admin"))
		Expect(consumer.byServer["rays.echo.primary"]).To(HaveLen(1))
		Expect(consumer.byServer["rays.echo.primary"][0].RuleName()).To(Equal("echo-primary"))
		Expect(consumer.byServer["shared"]).To(HaveLen(1))
		Expect(consumer.byServer["shared"][0].RuleName()).To(Equal("generic-shared"))

		Expect(consumer.byFiberServer).To(HaveLen(2))
		Expect(consumer.byFiberServer["primary"][0].RuleName()).To(Equal("fiber-primary"))
		Expect(consumer.byFiberServer["admin"][0].RuleName()).To(Equal("fiber-admin"))

		Expect(consumer.byEchoServer).To(HaveLen(1))
		Expect(consumer.byEchoServer["primary"][0].RuleName()).To(Equal("echo-primary"))
	})
})
