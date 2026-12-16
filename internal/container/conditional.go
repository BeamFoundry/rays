package container

import (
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

var _ BeamConditionEvaluator = &ConditionalOnProfileEvaluator{}

func (this *ConditionalOnProfileEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	reflectType := beam.AnnotatedType()
	vals, err := DefaultTypeCache.Parse[ConditionalOnProfile](reflectType)
	if err != nil {
		return false, err
	}

	rawProfiles := strings.TrimSpace(vals.GetOrDefault(NameAttribute, ""))
	if rawProfiles == "" {
		services.Get().Logger.Trace("Empty profile name, assuming true", "type", reflectType.Elem().Name())
		return true, nil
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
				return true, nil
			}
			services.Get().Logger.Trace("Negated profile is active", "type", reflectType.Name(), "profile", negatedProfile)
			continue
		}
		if slices.Contains(activeProfiles, profile) {
			services.Get().Logger.Trace("Profile found", "type", reflectType.Name(), "profile", profile)
			return true, nil
		}
		services.Get().Logger.Trace("Profile not found", "type", reflectType.Name(), "profile", profile)
	}
	return false, nil
}

//---

type ConditionalOnPropertyEvaluator struct {
	ConditionalOnProperty
}

var _, _ = any(&ConditionalOnPropertyEvaluator{}).(BeamConditionEvaluator)

var _ BeamConditionEvaluator = &ConditionalOnPropertyEvaluator{}

func (this *ConditionalOnPropertyEvaluator) EvaluateBeamCondition(beam Beam, container InitializingContext) (bool, Error) {
	reflectType := beam.AnnotatedType()
	vals, err := DefaultTypeCache.Parse[ConditionalOnProperty](reflectType)
	if err != nil {
		return false, err
	}

	name := vals.GetOrDefault(NameAttribute, "")
	having := vals.GetOrDefault("HavingValue", "")
	matchIfMissing := vals.GetOrDefault("MatchIfMissing", false)

	log := services.Get().Logger.With("beam", beam.Type(), "name", name)
	if name == "" {
		log.Trace("Name not found")
		return true, nil
	}

	if value, ok := container.ConfigValue(name); ok {
		log.Trace("Config value found", "beam", beam.Type())
		if having != "" {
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
type ConditionOnAllEvaluator struct {
	BeamConditional
	conditions []BeamConditionEvaluator
}

func AllCondition(conditions []BeamConditionEvaluator) BeamConditionEvaluator {
	return &ConditionOnAllEvaluator{conditions: conditions}
}

func (this *ConditionOnAllEvaluator) EvaluateBeamCondition(beam Beam, environment InitializingContext) (bool, Error) {
	for _, field := range DefaultTypeCache.FindFieldsForInterface[BeamConditional](beam.AnnotatedType()) {
		if _, err := DefaultTypeCache.ParseField(&field); err != nil {
			return false, err
		}
	}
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
