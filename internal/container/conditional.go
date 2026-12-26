package container

import (
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

//---

type ConditionalOnProfileEvaluator struct {
	ConditionalOnProfile
}

var _, _ = any(&ConditionalOnProfileEvaluator{}).(BeamConditionEvaluator)

var (
	_ BeamConditionEvaluator      = &ConditionalOnProfileEvaluator{}
	_ FieldBeamConditionEvaluator = &ConditionalOnProfileEvaluator{}
)

func (this *ConditionalOnProfileEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	field := DefaultTypeCache.FindFieldWithAnnotation[ConditionalOnProfile](beam.AnnotatedType())
	return this.EvaluateFieldCondition(beam, field, environment)
}

func (this *ConditionalOnProfileEvaluator) EvaluateFieldCondition(beam Beam, field *reflect.StructField, environment InitializingContext) (bool, Error) {
	vals, err := DefaultTypeCache.ParseField(field)
	if err != nil {
		return false, err
	}

	if !vals.Has(NameAttribute) {
		services.Get().Logger.Trace("Empty profile name, assuming true", "type", beam.Type())
		return true, nil
	}
	rawProfiles := strings.TrimSpace(vals.GetOrDefault(NameAttribute, ""))
	if rawProfiles == "" {
		services.Get().Logger.Trace("Blank profile expression, returning false", "type", beam.Type())
		return false, nil
	}
	activeProfiles := environment.ActiveProfiles()
	for profile := range strings.SplitSeq(rawProfiles, ",") {
		profile = strings.TrimSpace(profile)
		if profile == "" {
			continue
		}
		if negatedProfile, negated := strings.CutPrefix(profile, "!"); negated {
			negatedProfile = strings.TrimSpace(negatedProfile)
			if negatedProfile == "" {
				continue
			}
			if !slices.Contains(activeProfiles, negatedProfile) {
				services.Get().Logger.Trace("Negated profile not active", "type", beam.Type(), "profile", negatedProfile)
				return true, nil
			}
			services.Get().Logger.Trace("Negated profile is active", "type", beam.Type(), "profile", negatedProfile)
			continue
		}
		if slices.Contains(activeProfiles, profile) {
			services.Get().Logger.Trace("Profile found", "type", beam.Type(), "profile", profile)
			return true, nil
		}
		services.Get().Logger.Trace("Profile not found", "type", beam.Type(), "profile", profile)
	}
	return false, nil
}

//---

type ConditionalOnPropertyEvaluator struct {
	ConditionalOnProperty
}

var _, _ = any(&ConditionalOnPropertyEvaluator{}).(BeamConditionEvaluator)

var (
	_ BeamConditionEvaluator      = &ConditionalOnPropertyEvaluator{}
	_ FieldBeamConditionEvaluator = &ConditionalOnPropertyEvaluator{}
)

func (this *ConditionalOnPropertyEvaluator) EvaluateBeamCondition(beam Beam, container InitializingContext) (bool, Error) {
	field := DefaultTypeCache.FindFieldWithAnnotation[ConditionalOnProperty](beam.AnnotatedType())
	return this.EvaluateFieldCondition(beam, field, container)
}

func (this *ConditionalOnPropertyEvaluator) EvaluateFieldCondition(beam Beam, field *reflect.StructField, container InitializingContext) (bool, Error) {
	vals, err := DefaultTypeCache.ParseField(field)
	if err != nil {
		return false, err
	}

	if !vals.Has(NameAttribute) {
		services.Get().Logger.Trace("Name not found", "beam", beam.Type())
		return true, nil
	}

	name := strings.TrimSpace(vals.GetOrDefault(NameAttribute, ""))
	hasHaving := vals.Has("HavingValue")
	having := vals.GetOrDefault("HavingValue", "")
	matchIfMissing := vals.GetOrDefault("MatchIfMissing", false)

	log := services.Get().Logger.With("beam", beam.Type(), "name", name)
	if name == "" {
		log.Trace("Blank property name, returning MatchIfMissing", "matchIfMissing", matchIfMissing)
		return matchIfMissing, nil
	}

	if value, ok := container.ConfigValue(name); ok {
		log.Trace("Config value found", "beam", beam.Type())
		if hasHaving {
			log.Trace("Evaluating having value", "having", having, "value", value)
			return having == value, nil
		}

		if boolValue, parseErr := strconv.ParseBool(value); parseErr == nil {
			log.Trace("Returning ParseBool", "boolValue", boolValue)
			return boolValue, nil
		}
		log.Trace("ParseBool failed, returning true", "value", value)
		return true, nil
	}

	log.Trace("Returning MatchIfMissing", "matchIfMissing", matchIfMissing)
	return matchIfMissing, nil
}

//---

type ConditionalOnMissingBeamEvaluator struct {
	ConditionalOnMissingBeam
}

var _, _ = any(&ConditionalOnMissingBeamEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnMissingBeamEvaluator{}

func (this *ConditionalOnMissingBeamEvaluator) EvaluateBeamCondition(beam Beam, container InitializingContext) (bool, Error) {
	reflectType := beam.Type()
	beams := container.FindBeams(reflectType)
	services.Get().Logger.Trace("Evaluating beam", "type", reflectType, "quantity", len(beams))

	if len(beams) > 1 {
		services.Get().Logger.Trace("Found different beam, returning false", "type", reflectType)
		return false, nil
	}
	services.Get().Logger.Trace("Returning true", "type", reflectType)
	return true, nil
}

//---

type CGODetector struct{}

func (this CGODetector) IsCGOEnabled() bool {
	var cgoEnabled bool
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, bs := range bi.Settings {
			if bs.Key == "CGO_ENABLED" && bs.Value == "1" {
				cgoEnabled = true
			}
		}
	}
	return cgoEnabled
}

type ConditionalOnNoCGOEvaluator struct {
	CGODetector
	ConditionalOnNoCGO
}

var _, _ = any(&ConditionalOnNoCGOEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnNoCGOEvaluator{}

func (this *ConditionalOnNoCGOEvaluator) EvaluateBeamCondition(_ Beam, _ InitializingContext) (bool, Error) {
	return !this.IsCGOEnabled(), nil
}

type ConditionalOnCGOEvaluator struct {
	CGODetector
	ConditionalOnCGO
}

var _, _ = any(&ConditionalOnCGOEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnCGOEvaluator{}

func (this *ConditionalOnCGOEvaluator) EvaluateBeamCondition(_ Beam, _ InitializingContext) (bool, Error) {
	return this.IsCGOEnabled(), nil
}

// ---

type conditionScopedBeam struct {
	Beam
	annotatedType reflect.Type
}

func (this *conditionScopedBeam) AnnotatedType() reflect.Type {
	return this.annotatedType
}

func scopedBeamForField(beam Beam, field *reflect.StructField, groupType reflect.Type) Beam {
	if groupType == nil {
		return beam
	}
	return &conditionScopedBeam{
		Beam:          beam,
		annotatedType: DefaultTypeCache.ScopedAnnotationType(field),
	}
}

type conditionOutcome uint8

const (
	conditionFalse conditionOutcome = iota
	conditionTrue
	conditionUndecided
)

type partialConditionEvaluator interface {
	evaluatePartial(beam Beam, environment InitializingContext) (conditionOutcome, Error)
}

type fieldConditionEvaluator struct {
	groupType   reflect.Type
	evaluator   BeamConditionEvaluator
	field       reflect.StructField
	isPostEvent bool
}

func (this *fieldConditionEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	if fieldEval, ok := this.evaluator.(FieldBeamConditionEvaluator); ok {
		return fieldEval.EvaluateFieldCondition(beam, &this.field, environment)
	}
	targetBeam := scopedBeamForField(beam, &this.field, this.groupType)
	return this.evaluator.EvaluateBeamCondition(targetBeam, environment)
}

func (this *fieldConditionEvaluator) evaluatePartial(beam Beam, environment InitializingContext) (conditionOutcome, Error) {
	if this.isPostEvent {
		return conditionUndecided, nil
	}
	ok, err := this.EvaluateBeamCondition(beam, environment)
	if err != nil {
		return conditionFalse, err
	}
	if ok {
		return conditionTrue, nil
	}
	return conditionFalse, nil
}

type passOneConditionEvaluator struct {
	root partialConditionEvaluator
}

func (this *passOneConditionEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	outcome, err := this.root.evaluatePartial(beam, environment)
	if err != nil {
		return false, err
	}
	return outcome != conditionFalse, nil
}

type ConditionOnAllEvaluator struct {
	conditions []BeamConditionEvaluator
}

func AllConditions(conditions []BeamConditionEvaluator) BeamConditionEvaluator {
	return &ConditionOnAllEvaluator{conditions: conditions}
}

func (this *ConditionOnAllEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	for _, condition := range this.conditions {
		ok, err := condition.EvaluateBeamCondition(beam, environment)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func (this *ConditionOnAllEvaluator) evaluatePartial(beam Beam, environment InitializingContext) (conditionOutcome, Error) {
	undecided := false
	for _, condition := range this.conditions {
		outcome, err := condition.(partialConditionEvaluator).evaluatePartial(beam, environment)
		if err != nil {
			return conditionFalse, err
		}
		if outcome == conditionFalse {
			return conditionFalse, nil
		}
		if outcome == conditionUndecided {
			undecided = true
		}
	}
	if undecided {
		return conditionUndecided, nil
	}
	return conditionTrue, nil
}

type ConditionOnAnyEvaluator struct {
	conditions []BeamConditionEvaluator
}

func AnyConditions(conditions []BeamConditionEvaluator) BeamConditionEvaluator {
	return &ConditionOnAnyEvaluator{conditions: conditions}
}

func (this *ConditionOnAnyEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	for _, condition := range this.conditions {
		ok, err := condition.EvaluateBeamCondition(beam, environment)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func (this *ConditionOnAnyEvaluator) evaluatePartial(beam Beam, environment InitializingContext) (conditionOutcome, Error) {
	undecided := false
	for _, condition := range this.conditions {
		outcome, err := condition.(partialConditionEvaluator).evaluatePartial(beam, environment)
		if err != nil {
			return conditionFalse, err
		}
		if outcome == conditionTrue {
			return conditionTrue, nil
		}
		if outcome == conditionUndecided {
			undecided = true
		}
	}
	if undecided {
		return conditionUndecided, nil
	}
	return conditionFalse, nil
}
