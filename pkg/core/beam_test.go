package core_test

import (
	"reflect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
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

type (
	TestFiberServer interface {
		Server
		_TestFiberServer()
	}
	TestEchoServer interface {
		Server
		_TestEchoServer()
	}
	TestHttpServer interface {
		Server
		_TestHttpServer()
	}
	TestSubFiberServer interface {
		TestHttpServer
		_TestSubFiberServer()
	}
	TestParentOnlyServer interface {
		Server
		_TestParentOnlyServer()
	}
	TestChildOnlyServer interface {
		Server
		_TestChildOnlyServer()
	}
	TestUnregisteredServer interface {
		Server
		_TestUnregisteredServer()
	}
	TestEmptyParentServer interface {
		Server
		_TestEmptyParentServer()
	}
	TestErrorParentServer interface {
		Server
		_TestErrorParentServer()
	}
	TestMultiParentAttr interface {
		Primary
		Server
		_TestMultiParentAttr()
	}
	TestRootDerivedAttr interface {
		BeamAttribute
		_TestRootDerivedAttr()
	}
	TestDuplicateAttr interface {
		BeamAttribute
		_TestDuplicateAttr()
	}
	TestChildOfDuplicateAttr interface {
		TestDuplicateAttr
		_TestChildOfDuplicateAttr()
	}
)

type TestFiberServerEvaluator struct {
	TestFiberServer
}

type TestEchoServerEvaluator struct {
	TestEchoServer
}

type TestHttpServerEvaluator struct {
	TestHttpServer
}

type TestSubFiberServerEvaluator struct {
	TestSubFiberServer
}

type TestParentOnlyServerEvaluator struct {
	TestParentOnlyServer
}

type TestChildOnlyServerEvaluator struct {
	TestChildOnlyServer
}

type TestEmptyParentServerEvaluator struct {
	TestEmptyParentServer
}

type TestErrorParentServerEvaluator struct {
	TestErrorParentServer
}

type TestMultiParentAttrEvaluator struct {
	TestMultiParentAttr
}

type TestRootDerivedAttrEvaluator struct {
	TestRootDerivedAttr
}

type TestDuplicateAttrEvaluatorOne struct {
	TestDuplicateAttr
}

type TestDuplicateAttrEvaluatorTwo struct {
	TestDuplicateAttr
}

type TestChildOfDuplicateAttrEvaluator struct {
	TestChildOfDuplicateAttr
}

type TestUnboundAttrEvaluator struct{}

type TestBaseAttrEvaluator struct {
	BeamAttribute
}

var (
	_, _ = any(&TestFiberServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestEchoServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestHttpServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestSubFiberServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestParentOnlyServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestChildOnlyServerEvaluator{}).(BeamAttributeEvaluator)
	_, _ = any(&TestEmptyParentServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestErrorParentServerEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestMultiParentAttrEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestRootDerivedAttrEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestDuplicateAttrEvaluatorOne{}).(BeamAttributeEvaluator)
	_, _ = any(&TestDuplicateAttrEvaluatorTwo{}).(BeamAttributeEvaluator)
	_, _ = any(&TestChildOfDuplicateAttrEvaluator{}).(DerivedBeamAttributeEvaluator)
	_, _ = any(&TestUnboundAttrEvaluator{}).(BeamAttributeEvaluator)
	_, _ = any(&TestBaseAttrEvaluator{}).(BeamAttributeEvaluator)
)

func (this *TestFiberServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[TestFiberServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *TestFiberServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "rays.fiber." + beam.Attributes()["TestFiberServer"], nil
}

func (this *TestEchoServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[TestEchoServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *TestEchoServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "rays.echo." + beam.Attributes()["TestEchoServer"], nil
}

func (this *TestHttpServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[TestHttpServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *TestHttpServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "rays.http." + beam.Attributes()["TestHttpServer"], nil
}

func (this *TestSubFiberServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[TestSubFiberServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *TestSubFiberServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "fiber." + beam.Attributes()["TestSubFiberServer"], nil
}

func (this *TestParentOnlyServerEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "", nil
}

func (this *TestParentOnlyServerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[TestParentOnlyServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return "rays.only." + vals.GetOrDefault("Name", "primary"), nil
}

func (this *TestChildOnlyServerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[TestChildOnlyServer](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", "primary"), nil
}

func (this *TestEmptyParentServerEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "primary", nil
}

func (this *TestEmptyParentServerEvaluator) EvaluateParentBeamAttribute(_ Beam) (string, Error) {
	return "", nil
}

func (this *TestErrorParentServerEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "primary", nil
}

func (this *TestErrorParentServerEvaluator) EvaluateParentBeamAttribute(_ Beam) (string, Error) {
	return "", NewError("ParentEvalError", "failed to evaluate parent attribute")
}

func (this *TestMultiParentAttrEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "multi", nil
}

func (this *TestMultiParentAttrEvaluator) EvaluateParentBeamAttribute(_ Beam) (string, Error) {
	return "parent", nil
}

func (this *TestRootDerivedAttrEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "root", nil
}

func (this *TestRootDerivedAttrEvaluator) EvaluateParentBeamAttribute(_ Beam) (string, Error) {
	return "parent", nil
}

func (this *TestDuplicateAttrEvaluatorOne) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "one", nil
}

func (this *TestDuplicateAttrEvaluatorTwo) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "two", nil
}

func (this *TestChildOfDuplicateAttrEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "child", nil
}

func (this *TestChildOfDuplicateAttrEvaluator) EvaluateParentBeamAttribute(_ Beam) (string, Error) {
	return "parent", nil
}

func (this *TestUnboundAttrEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "unbound", nil
}

func (this *TestBaseAttrEvaluator) EvaluateBeamAttribute(_ Beam) (string, Error) {
	return "base", nil
}

var _ = Describe("DerivedBeamAttributeEvaluator", func() {
	It("keeps plain Server working alongside derived Server evaluators", func() {
		type PlainServerBeam struct {
			Component
			Server `Name:"management"`
		}

		builder, err := NewBeamBuilder(reflect.TypeFor[*PlainServerBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam, err := builder.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam.Attributes()["Server"]).To(Equal("management"))
		Expect(beam.Attributes()).NotTo(HaveKey("TestFiberServer"))
		Expect(beam.Attributes()).NotTo(HaveKey("TestEchoServer"))
	})

	It("registers both derived and specialized parent attributes for Fiber and Echo", func() {
		type FiberPrimaryBeam struct {
			Component
			Primary
			TestFiberServer
		}
		type FiberAdminBeam struct {
			Component
			TestFiberServer `Name:"admin"`
		}
		type EchoPrimaryBeam struct {
			Component
			TestEchoServer `Name:"primary"`
		}

		b1, err := NewBeamBuilder(reflect.TypeFor[*FiberPrimaryBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam1, err := b1.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam1.Attributes()["Primary"]).To(Equal("primary"))
		Expect(beam1.Attributes()["TestFiberServer"]).To(Equal("primary"))
		Expect(beam1.Attributes()["Server"]).To(Equal("rays.fiber.primary"))

		b2, err := NewBeamBuilder(reflect.TypeFor[*FiberAdminBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam2, err := b2.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam2.Attributes()["TestFiberServer"]).To(Equal("admin"))
		Expect(beam2.Attributes()["Server"]).To(Equal("rays.fiber.admin"))

		b3, err := NewBeamBuilder(reflect.TypeFor[*EchoPrimaryBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam3, err := b3.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam3.Attributes()["TestEchoServer"]).To(Equal("primary"))
		Expect(beam3.Attributes()["Server"]).To(Equal("rays.echo.primary"))
	})

	It("supports parent-only and child-only derived attribute evaluators", func() {
		type ParentOnlyBeam struct {
			Component
			TestParentOnlyServer `Name:"admin"`
		}
		type ChildOnlyBeam struct {
			Component
			TestChildOnlyServer `Name:"custom"`
		}

		b1, err := NewBeamBuilder(reflect.TypeFor[*ParentOnlyBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam1, err := b1.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam1.Attributes()).NotTo(HaveKey("TestParentOnlyServer"))
		Expect(beam1.Attributes()["Server"]).To(Equal("rays.only.admin"))

		b2, err := NewBeamBuilder(reflect.TypeFor[*ChildOnlyBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam2, err := b2.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam2.Attributes()["TestChildOnlyServer"]).To(Equal("custom"))
		Expect(beam2.Attributes()).NotTo(HaveKey("Server"))
	})

	It("chains upward across multi-level single-parent hierarchies", func() {
		type SubFiberBeam struct {
			Component
			TestSubFiberServer `Name:"api"`
		}

		b, err := NewBeamBuilder(reflect.TypeFor[*SubFiberBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam, err := b.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam.Attributes()["TestSubFiberServer"]).To(Equal("api"))
		Expect(beam.Attributes()["TestHttpServer"]).To(Equal("fiber.api"))
		Expect(beam.Attributes()["Server"]).To(Equal("rays.http.fiber.api"))
	})

	It("skips derived attributes with no registered evaluator", func() {
		type UnregisteredBeam struct {
			Component
			TestUnregisteredServer `Name:"ignored"`
		}

		b, err := NewBeamBuilder(reflect.TypeFor[*UnregisteredBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam, err := b.Build()
		Expect(err).NotTo(HaveOccurred())
		Expect(beam.Attributes()).NotTo(HaveKey("TestUnregisteredServer"))
		Expect(beam.Attributes()).NotTo(HaveKey("Server"))
	})

	It("returns BeamAttributeConflict when both parent and derived attributes are embedded", func() {
		type ParentThenChild struct {
			Component
			Server          `Name:"api"`
			TestFiberServer `Name:"primary"`
		}
		type ChildThenParent struct {
			Component
			TestFiberServer `Name:"primary"`
			Server          `Name:"api"`
		}

		b1, err := NewBeamBuilder(reflect.TypeFor[*ParentThenChild]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b1.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("BeamAttributeConflict"))

		b2, err := NewBeamBuilder(reflect.TypeFor[*ChildThenParent]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b2.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("BeamAttributeConflict"))
	})

	It("returns BeamAttributeConflict when sibling derived attributes write the same parent key", func() {
		type SiblingConflictBeam struct {
			Component
			TestFiberServer `Name:"primary"`
			TestEchoServer  `Name:"primary"`
		}

		b, err := NewBeamBuilder(reflect.TypeFor[*SiblingConflictBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("BeamAttributeConflict"))
	})

	It("returns EmptyParentBeamAttribute when EvaluateParentBeamAttribute returns empty string", func() {
		type EmptyParentBeam struct {
			Component
			TestEmptyParentServer
		}

		b, err := NewBeamBuilder(reflect.TypeFor[*EmptyParentBeam]())
		Expect(err).NotTo(HaveOccurred())
		beam, err := b.Build()
		Expect(beam).To(BeNil())
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("EmptyParentBeamAttribute"))
	})

	It("propagates errors from EvaluateBeamAttribute and EvaluateParentBeamAttribute", func() {
		type BadTagFiberBeam struct {
			Component
			TestFiberServer `Unknown:"bad"`
		}
		type ErrorParentBeam struct {
			Component
			TestErrorParentServer
		}

		b1, err := NewBeamBuilder(reflect.TypeFor[*BadTagFiberBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b1.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AnnotationTagError"))

		b2, err := NewBeamBuilder(reflect.TypeFor[*ErrorParentBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b2.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ParentEvalError"))
	})

	It("returns AmbiguousParentBeamAttribute for multi-parent derived attributes", func() {
		type MultiParentBeam struct {
			Component
			TestMultiParentAttr
		}

		b, err := NewBeamBuilder(reflect.TypeFor[*MultiParentBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("AmbiguousParentBeamAttribute"))
	})

	It("returns InvalidDerivedBeamAttribute when a root BeamAttribute implements DerivedBeamAttributeEvaluator", func() {
		type RootDerivedBeam struct {
			Component
			TestRootDerivedAttr
		}

		b, err := NewBeamBuilder(reflect.TypeFor[*RootDerivedBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InvalidDerivedBeamAttribute"))
	})

	It("returns DuplicateBeamAttributeEvaluator on direct and parent duplicate evaluators", func() {
		type DuplicateAttrBeam struct {
			Component
			TestDuplicateAttr
		}
		type ChildOfDuplicateBeam struct {
			Component
			TestChildOfDuplicateAttr
		}

		b1, err := NewBeamBuilder(reflect.TypeFor[*DuplicateAttrBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b1.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("DuplicateBeamAttributeEvaluator"))

		b2, err := NewBeamBuilder(reflect.TypeFor[*ChildOfDuplicateBeam]())
		Expect(err).NotTo(HaveOccurred())
		_, err = b2.Build()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("DuplicateBeamAttributeEvaluator"))
	})
})
