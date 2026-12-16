package core_test

import (
	"reflect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/testing"
)

var _ = Describe("BeamBuilder", func() {
	It("can create beam for Interface", func() {
		type Foo interface {
			Foo() string
		}

		_, err := NewBeamBuilder(reflect.TypeFor[Foo]())
		Expect(err).NotTo(HaveOccurred())
	})
	It("can create beam for Pointer/Struct", func() {
		type Foo struct {
			Component
		}
		_, err := NewBeamBuilder(&Foo{})
		Expect(err).NotTo(HaveOccurred())
		_, err = NewBeamBuilder((*Foo)(nil))
		Expect(err).NotTo(HaveOccurred())
	})

	It("reject creating for other type other than Pointer/Struct", func() {
		_, err := NewBeamBuilder(reflect.TypeFor[BeamWithValue]())
		Expect(err).To(HaveOccurred())
	})

	It("can create beam with Prototype annotation", func() {
		type Foo struct {
			Prototype
		}

		AddBeamFor((*Foo)(nil))
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
	})

	It("can create beam with Scope annotation", func() {
		type Foo struct {
			BeamScopeAnnotation `Name:"Prototype"`
		}
		type FooShorthand struct {
			BeamScopeAnnotation `_:"Prototype"`
		}

		b, err := NewBeamBuilder((*Foo)(nil))
		Expect(err).NotTo(HaveOccurred())
		beam, err := b.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam.Scope()).To(Equal(BeamScope{}.New().PROTOTYPE))

		b2, err := NewBeamBuilder((*FooShorthand)(nil))
		Expect(err).NotTo(HaveOccurred())
		beam2, err := b2.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam2.Scope()).To(Equal(BeamScope{}.New().PROTOTYPE))
	})

	It("rejects beam with invalid Scope annotation tags", func() {
		type FooInvalidScope struct {
			BeamScopeAnnotation `Name:"Prototype" Extra:"invalid"`
		}

		_, err := NewBeamBuilder((*FooInvalidScope)(nil))
		Expect(err).To(HaveOccurred())
	})

	It("can create Prototype beam using WithScope", func() {
		type Foo struct {
			Component
		}
		b, err := NewBeamBuilder(reflect.TypeFor[*Foo]())
		Expect(err).NotTo(HaveOccurred())
		beam, err := b.WithScope(BeamScope{}.New().PROTOTYPE).Build()
		Expect(err).NotTo(HaveOccurred())
		err = GetContainer().Register(beam)
		Expect(err).NotTo(HaveOccurred())
		err = GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
	})

	Context("can set beam qualifier", func() {
		type Foo struct {
			Component
		}
		type FooBar struct {
			Component
			Qualifier `Name:"bar"`
		}
		type FooInvalidQualifier struct {
			Component
			Qualifier `Name:"bar" Qualifier:"baz"`
		}
		It("auto generated", func() {
			builder, err := NewBeamBuilder(reflect.TypeFor[*Foo]())
			Expect(err).NotTo(HaveOccurred())
			beam, err := builder.Build()
			Expect(err).NotTo(HaveOccurred())
			Expect(beam.Attributes()["Qualifier"]).To(Equal("foo"))
		})
		It("using WithQualifier", func() {
			builder, err := NewBeamBuilder(reflect.TypeFor[*Foo]())
			Expect(err).NotTo(HaveOccurred())
			beam, err := builder.WithQualifier("bar").Build()
			Expect(err).NotTo(HaveOccurred())
			Expect(beam.Attributes()["Qualifier"]).To(Equal("bar"))
		})
		It("using Qualifier annotation", func() {
			builder, err := NewBeamBuilder(reflect.TypeFor[*FooBar]())
			Expect(err).NotTo(HaveOccurred())
			beam, err := builder.Build()
			Expect(err).NotTo(HaveOccurred())
			Expect(beam.Attributes()["Qualifier"]).To(Equal("bar"))
		})
		It("returns an error on invalid Qualifier annotation", func() {
			builder, err := NewBeamBuilder(reflect.TypeFor[*FooInvalidQualifier]())
			Expect(err).NotTo(HaveOccurred())
			_, err = builder.Build()
			Expect(err).To(HaveOccurred())
		})
	})
})

type BeamWithNew struct {
	Component
	slice []string
}

func (this BeamWithNew) New() *BeamWithNew {
	this.slice = []string{"foo"}
	return &this
}

func (this *BeamWithNew) Length() int {
	return len(this.slice)
}

var _ = Describe("BeamWithNew", func() {
	It("can be created from constructor", func() {
		AddBeamFor((*BeamWithNew)(nil))
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beam := GetBeamDefaultInstance[*BeamWithNew]()
		Expect(beam.Length()).To(Equal(1))
	})
})
