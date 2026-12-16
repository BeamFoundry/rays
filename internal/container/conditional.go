package container

import (
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
)

//---

type ConditionalOnProfileEvaluator struct {
	ConditionalOnProfile
}

var _, _ = any(&ConditionalOnProfileEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnProfileEvaluator{}

func (this *ConditionalOnProfileEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) bool {
	reflectType := beam.AnnotatedType()
	vals, err := environment.TypeCache().Parse[ConditionalOnProfile](reflectType)
	if err != nil {
		err.LogError("beam", beam.Type())
		return false
	}

	rawProfiles := strings.TrimSpace(vals.GetOrDefault[string](NameAttribute, ""))
	if rawProfiles == "" {
		services.Get().Logger.Trace("Empty profile name, assuming true", "type", reflectType.Elem().Name())
		return true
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
				services.Get().Logger.Trace("Negated profile not active", "type", reflectType.Name(), "profile", negatedProfile)
				return true
			}
			services.Get().Logger.Trace("Negated profile is active", "type", reflectType.Name(), "profile", negatedProfile)
			continue
		}
		if slices.Contains(activeProfiles, profile) {
			services.Get().Logger.Trace("Profile found", "type", reflectType.Name(), "profile", profile)
			return true
		}
		services.Get().Logger.Trace("Profile not found", "type", reflectType.Name(), "profile", profile)
	}
	return false
}

//---

type ConditionalOnPropertyEvaluator struct {
	ConditionalOnProperty
}

var _, _ = any(&ConditionalOnPropertyEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnPropertyEvaluator{}

func (this *ConditionalOnPropertyEvaluator) EvaluateBeamCondition(beam Beam, container InitializingContext) bool {
	reflectType := beam.AnnotatedType()
	vals, err := container.TypeCache().Parse[ConditionalOnProperty](reflectType)
	if err != nil {
		err.LogError("beam", beam.Type())
		return false
	}

	name := vals.GetOrDefault[string](NameAttribute, "")
	having := vals.GetOrDefault[string]("HavingValue", "")
	matchIfMissing := vals.GetOrDefault[bool]("MatchIfMissing", false)

	log := services.Get().Logger.With("beam", beam.Type(), "name", name)
	if name == "" {
		log.Trace("Name not found")
		return true
	}

	if value, ok := container.ConfigValue(name); ok {
		log.Trace("Config value found", "beam", beam.Type())
		if having != "" {
			log.Trace("Evaluating having value", "having", having, "value", value)
			return having == value
		}

		boolValue, parseErr := strconv.ParseBool(value)
		if parseErr != nil {
			log.Trace("ParseBool failed, returning true", "value", value)
			return true
		}
		log.Trace("Returning ParseBool", "boolValue", boolValue)
		return boolValue
	}

	log.Trace("Returning MatchIfMissing", "matchIfMissing", matchIfMissing)
	return matchIfMissing
}

//---

type ConditionalOnMissingBeamEvaluator struct {
	ConditionalOnMissingBeam
}

var _, _ = any(&ConditionalOnMissingBeamEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnMissingBeamEvaluator{}

func (this *ConditionalOnMissingBeamEvaluator) EvaluateBeamCondition(beam Beam, container InitializingContext) bool {
	reflectType := beam.Type()
	beams := container.FindBeams(reflectType)
	services.Get().Logger.Trace("Evaluating beam", "type", reflectType, "quantity", len(beams))

	if len(beams) > 1 {
		services.Get().Logger.Trace("Found different beam, returning false", "type", reflectType)
		return false
	}
	services.Get().Logger.Trace("Returning true", "type", reflectType)
	return true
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

func (this *ConditionalOnNoCGOEvaluator) EvaluateBeamCondition(_ Beam, _ InitializingContext) bool {
	return !this.IsCGOEnabled()
}

type ConditionalOnCGOEvaluator struct {
	CGODetector
	ConditionalOnCGO
}

var _, _ = any(&ConditionalOnCGOEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnCGOEvaluator{}

func (this *ConditionalOnCGOEvaluator) EvaluateBeamCondition(_ Beam, _ InitializingContext) bool {
	return this.IsCGOEnabled()
}

// ---
type ConditionOnAllEvaluator struct {
	BeamConditional
	conditions []BeamConditionEvaluator
}

func AllCondition(conditions []BeamConditionEvaluator) BeamConditionEvaluator {
	return &ConditionOnAllEvaluator{conditions: conditions}
}

func (this *ConditionOnAllEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) bool {
	for _, condition := range this.conditions {
		if !condition.EvaluateBeamCondition(beam, environment) {
			return false
		}
	}

	return true
}
