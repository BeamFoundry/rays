// Package services holds the global cross-cutting service registry initialized
// during Rays bootstrap (logger, task scheduler, and localizer).
package services

import (
	"errors"
	"sync/atomic"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/internal/boot/scheduler"
)

// ErrTranslationNotFound is returned by [Localizer] implementations when no
// translation entry matches the requested key.
var ErrTranslationNotFound = errors.New("translation not found")

// Localizer provides localized message translation, pluralization, and range
// formatting using the active Rays locale without introducing package import cycles.
type Localizer interface {
	// Locale returns the native identifier of the currently active locale.
	Locale() string

	// Translate resolves the translation for key with optional positional parameters.
	Translate(key string, params ...string) (string, error)

	// Cardinal resolves the cardinal plural translation for key and num.
	Cardinal(key string, num float64) (string, error)

	// CardinalWithPrecision resolves the cardinal plural translation for key and num
	// formatted with the specified decimal precision.
	CardinalWithPrecision(key string, num float64, precision uint64) (string, error)

	// Ordinal resolves the ordinal plural translation for key and num.
	Ordinal(key string, num float64) (string, error)

	// OrdinalWithPrecision resolves the ordinal plural translation for key and num
	// formatted with the specified decimal precision.
	OrdinalWithPrecision(key string, num float64, precision uint64) (string, error)

	// Range resolves the range plural translation for key between num1 and num2.
	Range(key string, num1, num2 float64) (string, error)

	// RangeWithPrecision resolves the range plural translation for key between num1 and num2
	// formatted with the specified decimal precision.
	RangeWithPrecision(key string, num1, num2 float64, precision uint64) (string, error)
}

// noopLocalizer is the default fallback [Localizer] active before bootstrap
// localization is configured.
type noopLocalizer struct{}

var _ Localizer = noopLocalizer{}

// Locale implements [Localizer.Locale], returning an empty locale string.
func (noopLocalizer) Locale() string {
	return ""
}

// Translate implements [Localizer.Translate], always returning [ErrTranslationNotFound].
func (noopLocalizer) Translate(_ string, _ ...string) (string, error) {
	return "", ErrTranslationNotFound
}

// Cardinal implements [Localizer.Cardinal], always returning [ErrTranslationNotFound].
func (noopLocalizer) Cardinal(_ string, _ float64) (string, error) {
	return "", ErrTranslationNotFound
}

// CardinalWithPrecision implements [Localizer.CardinalWithPrecision], always returning [ErrTranslationNotFound].
func (noopLocalizer) CardinalWithPrecision(_ string, _ float64, _ uint64) (string, error) {
	return "", ErrTranslationNotFound
}

// Ordinal implements [Localizer.Ordinal], always returning [ErrTranslationNotFound].
func (noopLocalizer) Ordinal(_ string, _ float64) (string, error) {
	return "", ErrTranslationNotFound
}

// OrdinalWithPrecision implements [Localizer.OrdinalWithPrecision], always returning [ErrTranslationNotFound].
func (noopLocalizer) OrdinalWithPrecision(_ string, _ float64, _ uint64) (string, error) {
	return "", ErrTranslationNotFound
}

// Range implements [Localizer.Range], always returning [ErrTranslationNotFound].
func (noopLocalizer) Range(_ string, _, _ float64) (string, error) {
	return "", ErrTranslationNotFound
}

// RangeWithPrecision implements [Localizer.RangeWithPrecision], always returning [ErrTranslationNotFound].
func (noopLocalizer) RangeWithPrecision(_ string, _, _ float64, _ uint64) (string, error) {
	return "", ErrTranslationNotFound
}

// Registry holds references to cross-cutting services initialized during boot.
type Registry struct {
	Localizer Localizer
	Logger    *logger.Logger
	Scheduler *scheduler.Scheduler
}

var current atomic.Pointer[Registry]

func init() {
	Reset()
}

// Get returns the currently active service registry.
func Get() *Registry {
	return current.Load()
}

// Register sets the global service registry. If r is nil, it does nothing.
func Register(r *Registry) {
	if r != nil {
		if r.Localizer == nil {
			r.Localizer = noopLocalizer{}
		}
		current.Store(r)
	}
}

// Reset restores the default registry with a fallback Logger, Scheduler, and Localizer.
func Reset() {
	current.Store(&Registry{
		Logger:    logger.NewLogger(),
		Scheduler: scheduler.NewScheduler(scheduler.DefaultPoolSize),
		Localizer: noopLocalizer{},
	})
}
