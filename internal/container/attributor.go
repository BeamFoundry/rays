package container

import (
	. "github.com/BeamFoundry/rays/pkg/core"
)

// QualifierAttribute represents the attribute key used to identify a beam's qualifier.
const QualifierAttribute = "Qualifier"

const NameAttribute = "Name"

type PrimaryEvaluator struct {
	Primary
}

var _, _ = any(&PrimaryEvaluator{}).(BeamAttributeEvaluator)

var _ BeamAttributeEvaluator = &PrimaryEvaluator{}

// EvaluateBeamAttribute implements [BeamAttributeEvaluator].
func (this *PrimaryEvaluator) EvaluateBeamAttribute(_ Beam) string {
	return "primary"
}

type QualifierEvaluator struct {
	Qualifier
}

var _, _ = any(&QualifierEvaluator{}).(BeamAttributeEvaluator)

var _ BeamAttributeEvaluator = &QualifierEvaluator{}

// EvaluateBeamAttribute implements [BeamAttributeEvaluator].
func (q *QualifierEvaluator) EvaluateBeamAttribute(beam Beam) string {
	vals, err := DefaultTypeCache.Parse[Qualifier](beam.AnnotatedType())
	if err != nil {
		err.LogError("beam", beam.Type())
		return ""
	}
	return vals.GetOrDefault[string](NameAttribute, "")
}

type ServerEvaluator struct {
	Server
}

var _, _ = any(&ServerEvaluator{}).(BeamAttributeEvaluator)

var _ BeamAttributeEvaluator = &ServerEvaluator{}

// EvaluateBeamAttribute implements [BeamAttributeEvaluator].
func (q *ServerEvaluator) EvaluateBeamAttribute(beam Beam) string {
	vals, err := DefaultTypeCache.ParseForInterface[Server](beam.AnnotatedType())
	if err != nil {
		err.LogError("beam", beam.Type())
		return ""
	}
	return vals.GetOrDefault[string](NameAttribute, "")
}
