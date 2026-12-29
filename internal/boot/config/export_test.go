package config

import (
	"reflect"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/pkg/i18n"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// Exported for internal package tests.
var (
	GetConfigLogger = func(c *Config) *logger.Logger {
		return c.state.getLogger()
	}
	GetConfigValidator = func(c *Config) i18n.MessageSourceValidator {
		return c.ensureValidator().get()
	}
	DeepCloneMap   = deepCloneMap
	DeepCloneSlice = deepCloneSlice
	Convert        = func(_ *Config, value any, t reflect.Type) (reflect.Value, Error) {
		return valueConverter{}.convert(value, t)
	}
	Validate = func(c *Config, obj any) Error {
		return c.ensureValidator().validate(obj)
	}
)
