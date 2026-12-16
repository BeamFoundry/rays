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
func (this *ConfigurationPropertiesBeamProvider) ProvideBeam(reflectType reflect.Type, container InitializingContext) (parent Beam, children []Beam) {
	children = []Beam{}

	foundry := func(context.Context) (any, Error) {
		ptr := reflect.New(reflectType.Elem()).Interface()
		vals, err := container.TypeCache().Parse[ConfigurationProperties](reflectType)
		if err != nil {
			return nil, err
		}
		if path := vals.GetOrDefault[string](NameAttribute, ""); path != "" {
			if err := container.ConfigUnmarshall(path, ptr); err != nil {
				if err.Name() == "KeyNotFoundError" {
					return ptr, nil
				}
				return nil, err
			}
		}
		return ptr, nil
	}
	//nolint:errcheck // Will not fail
	builder, _ := NewBeamBuilder(reflectType)
	parent = builder.WithFoundry(foundry).Build()

	return parent, children
}
