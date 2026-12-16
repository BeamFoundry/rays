package container

import (
	"context"
	"reflect"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type ConfigurationPropertiesBeamProvider struct {
	ConfigurationProperties
}

var _ BeamProvider = &ConfigurationPropertiesBeamProvider{}

var _, _ = any(&ConfigurationPropertiesBeamProvider{}).(BeamProvider)

// ProvideBeam implements [core.BeamProvider].
func (this *ConfigurationPropertiesBeamProvider) ProvideBeam(reflectType reflect.Type, container InitializingContext) (parent Beam, children []Beam, err Error) {
	children = []Beam{}

	vals, err := DefaultTypeCache.Parse[ConfigurationProperties](reflectType)
	if err != nil {
		return nil, children, err
	}
	path := vals.GetOrDefault[string](NameAttribute, "")

	foundry := func(context.Context) (any, Error) {
		ptr := reflect.New(reflectType.Elem()).Interface()
		if path != "" {
			if unmarshalErr := container.ConfigUnmarshall(path, ptr); unmarshalErr != nil {
				if unmarshalErr.Name() == "KeyNotFoundError" {
					return ptr, nil
				}
				return nil, unmarshalErr
			}
		}
		return ptr, nil
	}
	builder, err := NewBeamBuilder(reflectType)
	if err != nil {
		return nil, children, err
	}
	parent, err = builder.WithFoundry(foundry).Build()
	if err != nil {
		return nil, children, err
	}

	return parent, children, nil
}
