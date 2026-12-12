package config

import (
	"reflect"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/validator/v10"
)

// Exported for internal package tests.
var (
	GetConfigLogger = func(c *Config) *logger.Logger {
		return c.logger
	}
	GetConfigValidator = func(c *Config) *validator.Validate {
		return c.validator
	}
	DeepCloneMap = func(m map[string]any) map[string]any {
		return (&Config{}).deepCloneMap(m)
	}
	DeepCloneSlice = func(s []any) []any {
		return (&Config{}).deepCloneSlice(s)
	}
	Convert = func(c *Config, value any, t reflect.Type) (reflect.Value, Error) {
		return c.convert(value, t)
	}
	Validate = func(c *Config, obj any) Error {
		return c.validate(obj)
	}
)
