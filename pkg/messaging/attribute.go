package messaging

import (
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// BrokerAttributeName is the [Beam.Attributes] key written by [BrokerEvaluator].
const BrokerAttributeName = "Broker"

// Broker is a [BeamAttribute] marking which messaging broker (for example "default",
// "kafka:orders", or a backend-derived name such as "rays.watermill.primary") a Beam
// belongs to or targets.
//
// Backend modules (such as rays-watermill) can derive a specialized attribute embedding
// Broker with a [DerivedBeamAttributeEvaluator] (mirroring [Server] and FiberServer).
type Broker interface {
	BeamAttribute
	_Broker()
	_Name_Broker() string
}

// BrokerEvaluator evaluates the [Broker] [BeamAttribute] from its `Name` struct tag.
type BrokerEvaluator struct {
	Broker
}

var (
	_, _                        = any(&BrokerEvaluator{}).(BeamAttributeEvaluator)
	_    BeamAttributeEvaluator = &BrokerEvaluator{}
)

// EvaluateBeamAttribute implements [BeamAttributeEvaluator].
func (e *BrokerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[Broker](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	return vals.GetOrDefault("Name", ""), nil
}
