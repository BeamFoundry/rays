package container_test

import (
	"reflect"
	"runtime/debug"
	"testing/fstest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/container"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
)

type BeamWithCondition struct {
	Configuration
	condition BeamConditionEvaluator
	beam      *BeamWithValue
}

func (this *BeamWithCondition) BeamWithValue() *BeamWithValue {
	return this.beam
}

func (this *BeamWithCondition) PostConstruct() Error {
	this.beam = (&BeamWithValue{}).WithValue("test")
	return nil
}

func (this *BeamWithCondition) Condition() BeamConditionEvaluator {
	return this.condition
}

type BeamWithProfileAnnotation struct {
	Component
	ConditionalOnProfile `Name:"testing"`
}

/*
func (this *BeamWithProfileAnnotation) Profile() string {
	return "testing"
}
*/

type BeamMissingBeamCondition struct {
	Configuration
	ConditionalOnMissingBeam
}

func (this *BeamMissingBeamCondition) Beam() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("registered")
}

var _ = Describe("Conditional", func() {
	Describe("ProfileCondition", func() {
		type BeamProfileCondition struct {
			Component
			ConditionalOnProfile `Name:"accepted"`
		}

		It("can accept Beam with Conditional annotation", func() {
			AddBeamFor(&BeamProfileCondition{})
			Expect(GetContainer().SetActiveProfiles([]string{"accepted"})).NotTo(HaveOccurred())

			if err := GetContainer().Initialize(); true {
				Expect(err).NotTo(HaveOccurred())
			}
			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamProfileCondition]())
			Expect(beams).To(HaveLen(1))
		})

		It("accepts ConditionalOnProfile with '_' shorthand and fails initialization on invalid tags", func() {
			type BeamProfileShorthand struct {
				Component
				ConditionalOnProfile `_:"accepted"`
			}
			type BeamProfileProdShorthand struct {
				Component
				ConditionalOnProfile `_:"prod"`
			}
			type BeamProfileInvalidTag struct {
				Component
				ConditionalOnProfile `InvalidTag:"accepted"`
			}
			AddBeamFor(&BeamProfileShorthand{})
			AddBeamFor(&BeamProfileProdShorthand{})
			Expect(GetContainer().SetActiveProfiles([]string{"accepted"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamProfileShorthand]())).To(HaveLen(1))
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamProfileProdShorthand]())).To(BeEmpty())

			GetContainer().Reset()
			AddBeamFor(&BeamProfileInvalidTag{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())
		})

		It("can reject Beam with Conditional annotation", func() {
			AddBeamFor(&BeamProfileCondition{})
			Expect(GetContainer().SetActiveProfiles([]string{"refused"})).NotTo(HaveOccurred())

			if err := GetContainer().Initialize(); true {
				Expect(err).NotTo(HaveOccurred())
			}
			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamProfileCondition]())
			Expect(beams).To(BeEmpty())
		})

		It("can accept an empty profile", func() {
			AddBeamFor(&BeamEmptyProfileCondition{})
			err := GetContainer().Initialize()
			Expect(err).NotTo(HaveOccurred())
			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(1))
		})

		Context("with negative profiles", func() {
			type BeamNegatedProfile struct {
				Component
				ConditionalOnProfile `Name:"!p2"`
			}
			type BeamPositiveOrNegatedProfile struct {
				Component
				ConditionalOnProfile `Name:"p1,!p2"`
			}
			type BeamMultipleNegatedProfiles struct {
				Component
				ConditionalOnProfile `Name:"!p1,!p2"`
			}
			type BeamSpacedAndEmptyTokens struct {
				Component
				ConditionalOnProfile `Name:"p1, , !, !p2"`
			}

			It("activates a negated profile when that profile is not active and rejects when active", func() {
				AddBeamFor(&BeamNegatedProfile{})
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamNegatedProfile]())).To(HaveLen(1))

				GetContainer().Reset()
				AddBeamFor(&BeamNegatedProfile{})
				Expect(GetContainer().SetActiveProfiles([]string{"p1"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamNegatedProfile]())).To(HaveLen(1))

				GetContainer().Reset()
				AddBeamFor(&BeamNegatedProfile{})
				Expect(GetContainer().SetActiveProfiles([]string{"p2"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamNegatedProfile]())).To(BeEmpty())
			})

			It("evaluates combined p1,!p2 with OR semantics", func() {
				// p1 active -> true
				AddBeamFor(&BeamPositiveOrNegatedProfile{})
				Expect(GetContainer().SetActiveProfiles([]string{"p1"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamPositiveOrNegatedProfile]())).To(HaveLen(1))

				// p1 and p2 both active -> true (p1 is active)
				GetContainer().Reset()
				AddBeamFor(&BeamPositiveOrNegatedProfile{})
				Expect(GetContainer().SetActiveProfiles([]string{"p1", "p2"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamPositiveOrNegatedProfile]())).To(HaveLen(1))

				// p3 active (neither p1 nor p2) -> true (p2 is not active)
				GetContainer().Reset()
				AddBeamFor(&BeamPositiveOrNegatedProfile{})
				Expect(GetContainer().SetActiveProfiles([]string{"p3"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamPositiveOrNegatedProfile]())).To(HaveLen(1))

				// no active profiles -> true (p2 is not active)
				GetContainer().Reset()
				AddBeamFor(&BeamPositiveOrNegatedProfile{})
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamPositiveOrNegatedProfile]())).To(HaveLen(1))

				// only p2 active -> false (p1 not active AND p2 is active)
				GetContainer().Reset()
				AddBeamFor(&BeamPositiveOrNegatedProfile{})
				Expect(GetContainer().SetActiveProfiles([]string{"p2"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamPositiveOrNegatedProfile]())).To(BeEmpty())
			})

			It("evaluates multiple negated profiles and ignores empty or bare negation tokens", func() {
				AddBeamFor(&BeamMultipleNegatedProfiles{})
				Expect(GetContainer().SetActiveProfiles([]string{"p1", "p2"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamMultipleNegatedProfiles]())).To(BeEmpty())

				GetContainer().Reset()
				AddBeamFor(&BeamMultipleNegatedProfiles{})
				Expect(GetContainer().SetActiveProfiles([]string{"p1"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamMultipleNegatedProfiles]())).To(HaveLen(1))

				GetContainer().Reset()
				AddBeamFor(&BeamSpacedAndEmptyTokens{})
				Expect(GetContainer().SetActiveProfiles([]string{"p2"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamSpacedAndEmptyTokens]())).To(BeEmpty())

				GetContainer().Reset()
				AddBeamFor(&BeamSpacedAndEmptyTokens{})
				Expect(GetContainer().SetActiveProfiles([]string{"other"})).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamSpacedAndEmptyTokens]())).To(HaveLen(1))
			})

			It("activates ConditionalOnProfile beams using rays.profiles.active from base config", func() {
				fsys := fstest.MapFS{
					"application.yaml": &fstest.MapFile{
						Data: []byte("rays:\n  profiles:\n    active: p2\n"),
					},
				}
				AddBeamFor(&BeamNegatedProfile{})
				AddBeamFor(&BeamPositiveOrNegatedProfile{})
				Expect(GetContainer().AddConfigFS(fsys)).NotTo(HaveOccurred())
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

				Expect(GetContainer().ActiveProfiles()).To(Equal([]string{"p2"}))
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamNegatedProfile]())).To(BeEmpty())
				Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamPositiveOrNegatedProfile]())).To(BeEmpty())
			})
		})
	})

	/*
		type BeamWithPropertyCondition struct {
			Component
			ConditionalOnProperty `Name:"config" `
		}
	*/

	Describe("PropertyCondition", func() {
		config := map[string]any{
			"string": "string",
			"true":   "true",
			"false":  "false",
			"empty":  "",
		}
		Context("If property condition value is not empty and key exist", func() {
			It("can accept Beam PropertyCondition if key exists and has correct value", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"string" HavingValue:"string"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(HaveLen(1))
			})

			It("can reject Beam PropertyCondition if key exists but has incorrect value", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"string" HavingValue:"not"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(BeEmpty())
			})
		})

		Context("If property key does not exist", func() {
			It("can accept Beam PropertyInMissingCondition if key does not exists", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"test" MatchIfMissing:"true"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(HaveLen(1))
			})

			It("can reject Beam PropertyCondition if key does not exists", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"test" MatchIfMissing:"false"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(BeEmpty())
			})
		})

		Context("If property condition value is empty", func() {
			It("can accept Beam PropertyCondition if config value evaluate to true", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"true"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(HaveLen(1))
			})

			It("can accept Beam PropertyCondition if config value does not evaluate to boolean", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"string"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(HaveLen(1))
			})
			It("can reject Beam PropertyCondition if config value evaluate to false", func() {
				type BeamPropertyCondition struct {
					Component
					ConditionalOnProperty `Name:"false"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyCondition{})
				if err := GetContainer().Initialize(); true {
					Expect(err).NotTo(HaveOccurred())
				}

				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamPropertyCondition]())
				Expect(beams).To(BeEmpty())
			})

			It("fails initialization when PropertyCondition annotation tags are invalid", func() {
				type BeamPropertyUnknownTag struct {
					Component
					ConditionalOnProperty `Name:"true" BadTag:"nope"`
				}
				type BeamPropertyInvalidBool struct {
					Component
					ConditionalOnProperty `Name:"missing" MatchIfMissing:"not-a-bool"`
				}
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyUnknownTag{})
				Expect(GetContainer().Initialize()).To(HaveOccurred())

				GetContainer().Reset()
				Expect(GetContainer().LoadConfig(config)).NotTo(HaveOccurred())
				AddBeamFor(&BeamPropertyInvalidBool{})
				Expect(GetContainer().Initialize()).To(HaveOccurred())
			})

			It("validates all BeamConditional tags before short-circuiting and propagates evaluator errors directly", func() {
				type BeamShortCircuitInvalidSecond struct {
					Component
					ConditionalOnProfile  `Name:"prod"`
					ConditionalOnProperty `Name:"missing" BadTag:"nope"`
				}
				Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
				AddBeamFor(&BeamShortCircuitInvalidSecond{})
				Expect(GetContainer().Initialize()).To(HaveOccurred())

				// Direct evaluator error paths.
				type badProfileBeam struct {
					Component
					ConditionalOnProfile `BadTag:"x"`
				}
				type badPropBeam struct {
					Component
					ConditionalOnProperty `BadTag:"x"`
				}
				profileBeam := NewBeamFor(&badProfileBeam{})
				_, err := (&container.ConditionalOnProfileEvaluator{}).EvaluateBeamCondition(profileBeam, GetContainer())
				Expect(err).To(HaveOccurred())

				propBeam := NewBeamFor(&badPropBeam{})
				_, err = (&container.ConditionalOnPropertyEvaluator{}).EvaluateBeamCondition(propBeam, GetContainer())
				Expect(err).To(HaveOccurred())

				all := container.AllConditions([]BeamConditionEvaluator{&failingConditionEvaluator{}})
				_, err = all.EvaluateBeamCondition(NewBeamFor(&BeamWithValue{}), GetContainer())
				Expect(err).To(HaveOccurred())

				anyEval := container.AnyConditions([]BeamConditionEvaluator{&failingConditionEvaluator{}})
				_, err = anyEval.EvaluateBeamCondition(NewBeamFor(&BeamWithValue{}), GetContainer())
				Expect(err).To(HaveOccurred())

				emptyAnyOk, err := container.AnyConditions(nil).EvaluateBeamCondition(NewBeamFor(&BeamWithValue{}), GetContainer())
				Expect(err).NotTo(HaveOccurred())
				Expect(emptyAnyOk).To(BeFalse())
			})
		})
	})

	Describe("MissingBeamCondition", func() {
		It("can accept Beam with MissingBeamCondition", func() {
			AddBeamFor(&BeamMissingBeamCondition{})
			if err := GetContainer().Initialize(); true {
				Expect(err).NotTo(HaveOccurred())
			}

			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("registered"))
			Expect(beams).To(HaveLen(1))
		})
		It("can reject Beam with MissingBeamCondition", func() {
			AddBeamFor(&BeamMissingBeamCondition{})
			AddBeamFor((&BeamWithValue{}).WithValue("testing"))
			if err := GetContainer().Initialize(); true {
				Expect(err).NotTo(HaveOccurred())
			}

			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(1))
			Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("testing"))
		})
	})
})

type failingConditionEvaluator struct{}

func (this *failingConditionEvaluator) EvaluateBeamCondition(Beam, InitializingContext) (bool, Error) {
	return false, NewError("ConditionEvalError", "synthetic condition failure")
}

type BeamEmptyProfileCondition struct {
	Configuration
	ConditionalOnProfile
	ConditionalOnProperty
}

func (this *BeamEmptyProfileCondition) Beam() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("registered")
}

type BeamEmptyPropertyCondition struct {
	Configuration
	ConditionalOnProperty `Name:"string"`
}

func (this *BeamEmptyPropertyCondition) Beam() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("registered")
}

var _ = Describe("Empty Profile Conditional", func() {
	It("can accept an empty profile", func() {
		AddBeamFor(&BeamEmptyProfileCondition{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
		Expect(beams).To(HaveLen(1))
	})
	It("can accept an empty property", func() {
		/*
			config := map[string]any{
				"string": "string",
			}
		*/
		AddBeamFor(&BeamEmptyPropertyCondition{})
		// GetContainer().LoadConfig(config)
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
		Expect(beams).To(BeEmpty())
	})
})

type BeamConfigurationWithAnnotedType struct {
	Configuration
}

func (this *BeamConfigurationWithAnnotedType) Beam1(_ struct{ Primary }) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("beam1")
}

func (this *BeamConfigurationWithAnnotedType) Beam2() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("beam2")
}

var _ = Describe("Register", func() {
	It("can register beam with annoted type", func() {
		AddBeamFor(&BeamConfigurationWithAnnotedType{})
		AddBeamFor(&BeamWithInject{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		instance := GetBeamDefaultInstance[*BeamWithInject]()
		Expect(instance.GetBeam().GetValue()).To(Equal("beam1"))
	})
})

type BeamWithConditionalAnnotationProperties struct {
	used bool
}

type BeamWithConditionalAnnotation struct {
	Configuration
	ConditionalOnProfile `Name:"activated"`
	beam                 *BeamWithValue
	properties           *BeamWithConditionalAnnotationProperties `@:"Inject"`
}

func (this *BeamWithConditionalAnnotation) BeamWithValue() *BeamWithValue {
	Expect(this.properties.used).To(BeTrue())
	return this.beam
}

func (this *BeamWithConditionalAnnotation) PostContruct() Error {
	this.beam = (&BeamWithValue{}).WithValue("registered")
	return nil
}

var _ = Describe("Register Conditional", func() {
	It("can register beam with conditional annotation", func() {
		AddBeamFor(&BeamWithConditionalAnnotationProperties{used: true})
		AddBeamFor(&BeamWithConditionalAnnotation{})
		Expect(GetContainer().SetActiveProfiles([]string{"activated"})).NotTo(HaveOccurred())
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
	})

	It("can refuse to register bean with conditional annotation", func() {
		AddBeamFor(&BeamWithConditionalAnnotationProperties{used: false})
		AddBeamFor(&BeamWithConditionalAnnotation{})
		Expect(GetContainer().SetActiveProfiles([]string{"disabled"})).NotTo(HaveOccurred())
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
		cb := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
		Expect(cb).To(BeEmpty())
	})
})

type ConditionalEmpty interface {
	BeamConditional
	Empty() string
}

type BeamWithEmptyCondition struct {
	Component
	ConditionalEmpty
}

// TODO Test with interface !!!

type BeamWithNullReturningMethod struct {
	Configuration
	register bool
}

func (this *BeamWithNullReturningMethod) BeamWithValue() *BeamWithValue {
	if !this.register {
		return nil
	}
	return (&BeamWithValue{}).WithValue("registered")
}

var _ = Describe("Register Null", func() {
	It("will load a beam with not defined Conditional Evaluator", func() {
		AddBeamFor(&BeamWithEmptyCondition{})
		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())
	})
	It("can refuse to register bean with nil returned", func() {
		AddBeamFor(&BeamWithNullReturningMethod{register: false})
		AddBeamFor((&BeamWithValue{}).WithValue("test"))

		err := GetContainer().Initialize()
		Expect(err).NotTo(HaveOccurred())

		cb := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
		Expect(cb).To(HaveLen(1))
		instance := GetBeamDefaultInstance[*BeamWithValue]()
		Expect(instance.GetValue()).To(Equal("test"))
	})
})

var _ = Describe("CGO", func() {
	type BeamOnCGO struct {
		Component
		ConditionalOnCGO
	}
	type BeamOnNoCGO struct {
		Component
		ConditionalOnNoCGO
	}
	It("will load a Beam on CGO/NoCGO", func() {
		AddBeamFor(&BeamOnCGO{})
		AddBeamFor(&BeamOnNoCGO{})
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
		cgo := GetContainer().FindBeams(reflect.TypeFor[*BeamOnCGO]())
		nocgo := GetContainer().FindBeams(reflect.TypeFor[*BeamOnNoCGO]())
		cgoEnabled := false
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, bs := range bi.Settings {
				if bs.Key == "CGO_ENABLED" && bs.Value == "1" {
					cgoEnabled = true
				}
			}
		}
		if cgoEnabled {
			Expect(cgo).To(HaveLen(1))
			Expect(nocgo).To(BeEmpty())
		} else {
			Expect(cgo).To(BeEmpty())
			Expect(nocgo).To(HaveLen(1))
		}
	})
})

type CustomGroupedCondition interface {
	BeamConditional
	_CustomGroupedCondition()
	_Name() string
}

type CustomGroupedConditionEvaluator struct {
	CustomGroupedCondition
}

var _, _ = any(&CustomGroupedConditionEvaluator{}).(BeamConditionEvaluator)

func (this *CustomGroupedConditionEvaluator) EvaluateBeamCondition(beam Beam, env InitializingContext) (bool, Error) {
	vals, err := DefaultTypeCache.Parse[CustomGroupedCondition](beam.AnnotatedType())
	if err != nil {
		return false, err
	}
	key := vals.GetOrDefault("Name", "")
	val, ok := env.ConfigValue(key)
	return ok && val == "match", nil
}

type CustomGenericGroupedCondition[T any] interface {
	BeamConditional
	_CustomGenericGroupedCondition(T)
	_Name() string
}

type CustomGenericGroupedConditionEvaluator struct {
	CustomGenericGroupedCondition[string]
}

var _, _ = any(&CustomGenericGroupedConditionEvaluator{}).(BeamConditionEvaluator)

func (this *CustomGenericGroupedConditionEvaluator) EvaluateBeamCondition(beam Beam, env InitializingContext) (bool, Error) {
	vals, err := DefaultTypeCache.Parse[CustomGenericGroupedCondition[string]](beam.AnnotatedType())
	if err != nil {
		return false, err
	}
	key := vals.GetOrDefault("Name", "")
	val, ok := env.ConfigValue(key)
	return ok && val == "generic-match", nil
}

type CustomErrorCondition interface {
	BeamConditional
	_CustomErrorCondition()
}

type CustomErrorConditionEvaluator struct {
	CustomErrorCondition
}

var _, _ = any(&CustomErrorConditionEvaluator{}).(BeamConditionEvaluator)

func (this *CustomErrorConditionEvaluator) EvaluateBeamCondition(_ Beam, _ InitializingContext) (bool, Error) {
	return false, NewError("CustomEvalError", "synthetic evaluator error")
}

type ChildErrorConditionConfig struct {
	Configuration
}

func (this *ChildErrorConditionConfig) FailingChild(
	_ struct {
		CustomErrorCondition
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("never")
}

type ChildMalformedGroupConfig struct {
	Configuration
}

func (this *ChildMalformedGroupConfig) BadGroupChild(
	_ struct {
		ConditionalOnAny[int]
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("never")
}

type GroupConfigParent struct {
	Configuration
	ConditionalOnAny[struct {
		ConditionalOnProfile  `Name:"dev"`
		ConditionalOnProperty `Name:"app.mock"`
	}]
}

func (this *GroupConfigParent) InheritedBeam() *BeamWithValue {
	return (&BeamWithValue{}).WithValue("inherited")
}

type GroupConfigMethod struct {
	Configuration
}

func (this *GroupConfigMethod) ConditionalChild(
	_ struct {
		ConditionalOnAny[struct {
			ConditionalOnProfile  `Name:"dev"`
			ConditionalOnProperty `Name:"app.method"`
		}]
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("method")
}

type MissingBeamAnyConfig struct {
	Configuration
}

func (this *MissingBeamAnyConfig) PrimaryImpl(
	_ struct {
		ConditionalOnProfile `Name:"primary"`
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("primary")
}

func (this *MissingBeamAnyConfig) FallbackOrForced(
	_ struct {
		ConditionalOnAny[struct {
			ConditionalOnProfile `Name:"force-fallback"`
			ConditionalOnMissingBeam
		}]
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("fallback")
}

type MissingBeamAllConfig struct {
	Configuration
}

func (this *MissingBeamAllConfig) PrimaryImpl(
	_ struct {
		ConditionalOnProfile `Name:"primary"`
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("primary")
}

func (this *MissingBeamAllConfig) DevFallback(
	_ struct {
		ConditionalOnAll[struct {
			ConditionalOnProfile `Name:"dev"`
			ConditionalOnMissingBeam
		}]
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("dev-fallback")
}

type PassOneRejectsDoomedPostConfig struct {
	Configuration
}

func (this *PassOneRejectsDoomedPostConfig) Fallback(
	_ struct {
		ConditionalOnMissingBeam
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("fallback")
}

func (this *PassOneRejectsDoomedPostConfig) DoomedCandidateWithPostGroup(
	_ struct {
		ConditionalOnProfile `Name:"prod"`
		ConditionalOnAny[struct {
			ConditionalOnProfile `Name:"force"`
			ConditionalOnMissingBeam
		}]
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("doomed-candidate")
}

func (this *PassOneRejectsDoomedPostConfig) DoomedCandidateWithFalseAny(
	_ struct {
		ConditionalOnAny[struct {
			_ ConditionalOnProfile `Name:"prod"`
			_ ConditionalOnProfile `Name:"staging"`
		}]
		ConditionalOnMissingBeam
	},
) *BeamWithValue {
	return (&BeamWithValue{}).WithValue("doomed-any")
}

var _ = Describe("ConditionalOnAll and ConditionalOnAny", func() {
	Describe("ConditionalOnAny", func() {
		type BeamAnyProfileOrProp struct {
			Component
			ConditionalOnAny[struct {
				ConditionalOnProfile  `Name:"dev"`
				ConditionalOnProperty `Name:"app.enabled"`
			}]
		}

		It("accepts when only the first condition matches", func() {
			AddBeamFor(&BeamAnyProfileOrProp{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamAnyProfileOrProp]())).To(HaveLen(1))
		})

		It("accepts when only the second condition matches", func() {
			AddBeamFor(&BeamAnyProfileOrProp{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"enabled": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamAnyProfileOrProp]())).To(HaveLen(1))
		})

		It("rejects when no condition in ConditionalOnAny matches", func() {
			AddBeamFor(&BeamAnyProfileOrProp{})
			Expect(GetContainer().SetActiveProfiles([]string{"prod"})).NotTo(HaveOccurred())
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"enabled": "false"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamAnyProfileOrProp]())).To(BeEmpty())
		})

		It("supports repeating the same condition type via blank fields", func() {
			type BeamRepeatedPropAny struct {
				Component
				ConditionalOnAny[struct {
					_ ConditionalOnProperty `Name:"app.a"`
					_ ConditionalOnProperty `Name:"app.b"`
				}]
			}

			AddBeamFor(&BeamRepeatedPropAny{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"a": "false", "b": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamRepeatedPropAny]())).To(HaveLen(1))

			GetContainer().Reset()
			AddBeamFor(&BeamRepeatedPropAny{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"a": "false", "b": "false"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamRepeatedPropAny]())).To(BeEmpty())
		})
	})

	Describe("ConditionalOnAll", func() {
		type BeamAllRepeatedProps struct {
			Component
			ConditionalOnAll[struct {
				_ ConditionalOnProperty `Name:"app.a"`
				_ ConditionalOnProperty `Name:"app.b"`
			}]
		}

		It("accepts only when all grouped conditions match", func() {
			AddBeamFor(&BeamAllRepeatedProps{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"a": "true", "b": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamAllRepeatedProps]())).To(HaveLen(1))

			GetContainer().Reset()
			AddBeamFor(&BeamAllRepeatedProps{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"a": "true", "b": "false"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamAllRepeatedProps]())).To(BeEmpty())
		})
	})

	Describe("Combining groups with top-level BeamConditional and nesting", func() {
		type BeamGroupAndDirect struct {
			Component
			ConditionalOnAny[struct {
				_ ConditionalOnProperty `Name:"app.a"`
				_ ConditionalOnProperty `Name:"app.b"`
			}]
			ConditionalOnProfile `Name:"dev"`
		}

		It("requires both the group and top-level BeamConditional to pass", func() {
			// Group passes, top-level passes -> accepted
			AddBeamFor(&BeamGroupAndDirect{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"b": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamGroupAndDirect]())).To(HaveLen(1))

			// Group passes, top-level fails -> rejected
			GetContainer().Reset()
			AddBeamFor(&BeamGroupAndDirect{})
			Expect(GetContainer().SetActiveProfiles([]string{"prod"})).NotTo(HaveOccurred())
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"b": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamGroupAndDirect]())).To(BeEmpty())

			// Group fails, top-level passes -> rejected
			GetContainer().Reset()
			AddBeamFor(&BeamGroupAndDirect{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamGroupAndDirect]())).To(BeEmpty())
		})

		It("supports nested ConditionalOnAny inside ConditionalOnAll and vice versa", func() {
			type BeamNestedCNF struct {
				Component
				ConditionalOnAll[struct {
					_ ConditionalOnAny[struct {
						_ ConditionalOnProperty `Name:"app.a"`
						_ ConditionalOnProperty `Name:"app.b"`
					}]
					_ ConditionalOnAny[struct {
						ConditionalOnProfile  `Name:"eu"`
						ConditionalOnProperty `Name:"app.c"`
					}]
				}]
			}

			// (a=false || b=true) && (eu=true || c=false) -> true
			AddBeamFor(&BeamNestedCNF{})
			Expect(GetContainer().SetActiveProfiles([]string{"eu"})).NotTo(HaveOccurred())
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"b": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamNestedCNF]())).To(HaveLen(1))

			// (a=false || b=true) && (eu=false || c=false) -> false
			GetContainer().Reset()
			AddBeamFor(&BeamNestedCNF{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"b": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamNestedCNF]())).To(BeEmpty())

			// Reused named group struct across sibling branches exercises shared-subgraph memoization
			type sharedCondBranch struct {
				ConditionalOnProfile  `Name:"eu"`
				ConditionalOnProperty `Name:"app.c"`
			}
			type BeamReusedSiblingGroups struct {
				Component
				ConditionalOnAll[struct {
					_ ConditionalOnAny[sharedCondBranch]
					_ ConditionalOnAny[sharedCondBranch]
				}]
			}

			GetContainer().Reset()
			AddBeamFor(&BeamReusedSiblingGroups{})
			Expect(GetContainer().SetActiveProfiles([]string{"eu"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamReusedSiblingGroups]())).To(HaveLen(1))
		})
	})

	Describe("Empty groups", func() {
		It("ignores empty groups as if they were not defined", func() {
			type BeamEmptyAny struct {
				Component
				ConditionalOnAny[struct{}]
			}
			type BeamEmptyAll struct {
				Component
				ConditionalOnAll[struct{}]
			}
			type BeamEmptyAnyWithProfile struct {
				Component
				ConditionalOnAny[struct{}]
				ConditionalOnProfile `Name:"dev"`
			}

			AddBeamFor(&BeamEmptyAny{})
			AddBeamFor(&BeamEmptyAll{})
			AddBeamFor(&BeamEmptyAnyWithProfile{})
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamEmptyAny]())).To(HaveLen(1))
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamEmptyAll]())).To(HaveLen(1))
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamEmptyAnyWithProfile]())).To(BeEmpty())

			GetContainer().Reset()
			AddBeamFor(&BeamEmptyAnyWithProfile{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamEmptyAnyWithProfile]())).To(HaveLen(1))
		})
	})

	Describe("PostEventFilter inside groups", func() {
		It("defers ConditionalOnMissingBeam inside ConditionalOnAny to pass 2", func() {
			// Primary active, force-fallback inactive -> only primary registered
			AddBeamFor(&MissingBeamAnyConfig{})
			Expect(GetContainer().SetActiveProfiles([]string{"primary"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(1))
			Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("primary"))

			// Primary inactive, force-fallback inactive -> fallback registered because primary was removed in pass 1
			GetContainer().Reset()
			AddBeamFor(&MissingBeamAnyConfig{})
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			beams = GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(1))
			Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("fallback"))

			// Both primary and force-fallback active -> both registered because profile branch of Any matches
			GetContainer().Reset()
			AddBeamFor(&MissingBeamAnyConfig{})
			Expect(GetContainer().SetActiveProfiles([]string{"primary", "force-fallback"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			beams = GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(2))
		})

		It("defers ConditionalOnMissingBeam inside ConditionalOnAll to pass 2", func() {
			// dev active, primary inactive -> dev-fallback registered
			AddBeamFor(&MissingBeamAllConfig{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(1))
			Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("dev-fallback"))

			// dev and primary both active -> dev-fallback rejected by ConditionalOnMissingBeam
			GetContainer().Reset()
			AddBeamFor(&MissingBeamAllConfig{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev", "primary"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			beams = GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
			Expect(beams).To(HaveLen(1))
			Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("primary"))
		})

		It("rejects definitely-false beams with post-event conditions in pass 1 so fallbacks stay deterministic", func() {
			for range 10 {
				GetContainer().Reset()
				AddBeamFor(&PassOneRejectsDoomedPostConfig{})
				Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
				beams := GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())
				Expect(beams).To(HaveLen(1))
				Expect(GetBeamDefaultInstance[*BeamWithValue]().GetValue()).To(Equal("fallback"))
			}
		})

		It("propagates evaluator errors during pass-1 partial evaluation of post-event condition trees", func() {
			type BeamPassOneAnyError struct {
				Component
				ConditionalOnAny[struct {
					CustomErrorCondition
					ConditionalOnMissingBeam
				}]
			}
			type BeamPassOneAllError struct {
				Component
				ConditionalOnAll[struct {
					CustomErrorCondition
					ConditionalOnMissingBeam
				}]
			}

			AddBeamFor(&BeamPassOneAnyError{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&BeamPassOneAllError{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())
		})
	})

	Describe("Configuration parent and method annotations", func() {
		It("applies ConditionalOnAny on Configuration parent and inherits to child methods", func() {
			AddBeamFor(&GroupConfigParent{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"mock": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())).To(HaveLen(1))

			GetContainer().Reset()
			AddBeamFor(&GroupConfigParent{})
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())).To(BeEmpty())
		})

		It("applies ConditionalOnAny on Configuration method anonymous struct", func() {
			AddBeamFor(&GroupConfigMethod{})
			Expect(GetContainer().LoadConfig(map[string]any{"app": map[string]any{"method": "true"}})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())).To(HaveLen(1))

			GetContainer().Reset()
			AddBeamFor(&GroupConfigMethod{})
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamWithValue]())).To(BeEmpty())
		})
	})

	Describe("Custom BeamConditionEvaluator compatibility", func() {
		It("evaluates legacy BeamConditionEvaluators inside ConditionalOnAny with repeated fields", func() {
			type BeamCustomGrouped struct {
				Component
				ConditionalOnAny[struct {
					_ CustomGroupedCondition `Name:"custom.first"`
					_ CustomGroupedCondition `Name:"custom.second"`
				}]
			}

			AddBeamFor(&BeamCustomGrouped{})
			Expect(GetContainer().LoadConfig(map[string]any{
				"custom": map[string]any{"first": "nope", "second": "match"},
			})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamCustomGrouped]())).To(HaveLen(1))

			GetContainer().Reset()
			AddBeamFor(&BeamCustomGrouped{})
			Expect(GetContainer().LoadConfig(map[string]any{
				"custom": map[string]any{"first": "nope", "second": "nope"},
			})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamCustomGrouped]())).To(BeEmpty())

			// Legacy evaluator for an exported instantiated generic marker interface inside a group
			type BeamGenericCustomGrouped struct {
				Component
				ConditionalOnAny[struct {
					_ CustomGenericGroupedCondition[string] `Name:"custom.first"`
					_ CustomGenericGroupedCondition[string] `Name:"custom.second"`
				}]
			}

			GetContainer().Reset()
			AddBeamFor(&BeamGenericCustomGrouped{})
			Expect(GetContainer().LoadConfig(map[string]any{
				"custom": map[string]any{"first": "nope", "second": "generic-match"},
			})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).NotTo(HaveOccurred())
			Expect(GetContainer().FindBeams(reflect.TypeFor[*BeamGenericCustomGrouped]())).To(HaveLen(1))
		})
	})

	Describe("Validation before short-circuiting", func() {
		It("fails initialization on invalid tags inside ConditionalOnAny even if first condition matches", func() {
			type BeamAnyInvalidSecondTag struct {
				Component
				ConditionalOnAny[struct {
					ConditionalOnProfile  `Name:"dev"`
					ConditionalOnProperty `Name:"app.x" BadTag:"nope"`
				}]
			}

			AddBeamFor(&BeamAnyInvalidSecondTag{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).To(HaveOccurred())
		})

		It("fails initialization on invalid tags inside ConditionalOnAll even if first condition fails", func() {
			type BeamAllInvalidSecondTag struct {
				Component
				ConditionalOnAll[struct {
					ConditionalOnProfile  `Name:"prod"`
					ConditionalOnProperty `Name:"app.x" BadTag:"nope"`
				}]
			}

			AddBeamFor(&BeamAllInvalidSecondTag{})
			Expect(GetContainer().SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(GetContainer().Initialize()).To(HaveOccurred())
		})

		It("fails initialization on malformed group annotations", func() {
			type BeamTaggedGroup struct { //nolint:tagliatelle // intentional invalid tag on generic group field
				Component
				ConditionalOnAny[struct {
					ConditionalOnProfile `Name:"dev"`
				}] `Name:"bad"`
			}
			type BeamNonStructGroup struct {
				Component
				ConditionalOnAll[int]
			}
			type BeamBadMemberGroup struct {
				Component
				ConditionalOnAny[struct {
					Name string
				}]
			}
			type BeamNestedBadTag struct {
				Component
				ConditionalOnAll[struct {
					ConditionalOnAny[struct {
						ConditionalOnProperty `Name:"app.x" BadTag:"nope"`
					}]
				}]
			}
			type cyclicMembers struct {
				_ ConditionalOnAll[cyclicMembers]
			}
			type BeamCyclicGroup struct {
				Component
				ConditionalOnAll[cyclicMembers]
			}

			AddBeamFor(&BeamTaggedGroup{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&BeamNonStructGroup{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&BeamBadMemberGroup{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&BeamNestedBadTag{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&BeamCyclicGroup{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&ChildMalformedGroupConfig{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())
		})

		It("propagates runtime evaluator errors on parent and child beams and fails on unresolved grouped evaluators", func() {
			type BeamParentEvalError struct {
				Component
				CustomErrorCondition
			}
			type BeamGroupWithoutEvaluator struct {
				Component
				ConditionalOnAny[struct {
					ConditionalEmpty
				}]
			}
			type BeamNestedGroupWithoutEvaluator struct {
				Component
				ConditionalOnAll[struct {
					ConditionalOnAny[struct {
						ConditionalEmpty
					}]
				}]
			}

			AddBeamFor(&BeamParentEvalError{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&ChildErrorConditionConfig{})
			Expect(GetContainer().Initialize()).To(HaveOccurred())

			GetContainer().Reset()
			AddBeamFor(&BeamGroupWithoutEvaluator{})
			err := GetContainer().Initialize()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidType"))

			GetContainer().Reset()
			AddBeamFor(&BeamNestedGroupWithoutEvaluator{})
			err = GetContainer().Initialize()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidType"))
		})
	})
})
