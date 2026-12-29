package container

import (
	"testing"

	"github.com/BeamFoundry/rays/pkg/core"
)

type partialConfiguration struct {
	core.Configuration
}

type invalidChild struct {
	Value int `@:"Inject"`
}

func (*partialConfiguration) First() *struct{} {
	return &struct{}{}
}

func (*partialConfiguration) Second() *invalidChild {
	return &invalidChild{}
}

func TestProviderValidationFailure(t *testing.T) {
	registry := NewRegistry()
	beam, err := registry.AddBeamFor(&partialConfiguration{})
	if beam != nil || err == nil || err.Name() != "InvalidFieldError" {
		t.Fatalf("expected invalid child to reject the configuration, got %v, %v", beam, err)
	}
	if len(registry.beams) != 0 || len(registry.parent) != 0 {
		t.Fatalf("failed registration left %d beams and %d parent entries", len(registry.beams), len(registry.parent))
	}
}
