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
		c.ensureReady()
		return c.state.getLogger()
	}
	GetConfigValidator = func(c *Config) i18n.MessageSourceValidator {
		c.ensureReady()
		return c.validator.get()
	}
	DeepCloneMap   = deepCloneMap
	DeepCloneSlice = deepCloneSlice
	Convert        = func(_ *Config, value any, t reflect.Type) (reflect.Value, Error) {
		return valueConverter{}.convert(value, t)
	}
	Validate = func(c *Config, obj any) Error {
		c.ensureReady()
		return c.validator.validate(obj)
	}
)
