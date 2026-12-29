package config

import (
	"maps"
	"slices"
	"strings"

	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/validator/v10"
)

const (
	initializationErrorName = "InitializationError"
	configErrorName         = "configError"
	keyNotFoundErrorName    = "KeyNotFoundError"
	invalidTypeKeyErrorName = "InvalidTypeKeyError"
	invalidPathErrorName    = "InvalidPathError"
	validationErrorName     = "ValidationError"
)

// KeyNotFoundError represents an error when a requested configuration key path does not exist.
type KeyNotFoundError struct {
	*DefaultError
}

// NewKeyNotFoundError constructs a KeyNotFoundError for the given key and failing path component.
func NewKeyNotFoundError(key, component string) *KeyNotFoundError {
	return &KeyNotFoundError{NewError(keyNotFoundErrorName, "Key not found", "key", key, "components", component)}
}

// InvalidTypeKeyError represents an error when traversing a key path encounters an incompatible data type.
type InvalidTypeKeyError struct {
	*DefaultError
}

// NewInvalidTypeKeyError constructs an InvalidTypeKeyError for the given key and incompatible path component.
func NewInvalidTypeKeyError(key, component string) *InvalidTypeKeyError {
	return &InvalidTypeKeyError{NewError(invalidTypeKeyErrorName, "Key wrong type", "key", key, "components", component)}
}

// InvalidPathError represents an error when a configuration key path is syntactically malformed.
type InvalidPathError struct {
	*DefaultError
}

// NewInvalidPathError constructs an InvalidPathError for the given malformed key path.
func NewInvalidPathError(path string) *InvalidPathError {
	return &InvalidPathError{NewError(invalidPathErrorName, "Invalid configuration path", "path", path)}
}

// ValidationError represents a configuration validation failure with localized field error messages.
type ValidationError struct {
	wrapped error
	*DefaultError
	translations validator.ValidationErrorsTranslations
}

// NewValidationError constructs a ValidationError wrapping err with localized field translations.
func NewValidationError(err error, translations validator.ValidationErrorsTranslations) *ValidationError {
	keys := slices.Sorted(maps.Keys(translations))
	msgs := make([]string, 0, len(keys))
	for _, k := range keys {
		msgs = append(msgs, translations[k])
	}
	return &ValidationError{
		wrapped:      err,
		DefaultError: NewError(validationErrorName, strings.Join(msgs, "; ")),
		translations: translations,
	}
}

// Unwrap returns the underlying validation error.
func (this *ValidationError) Unwrap() error {
	return this.wrapped
}

// Translations returns the localized field-level validation error messages.
func (this *ValidationError) Translations() validator.ValidationErrorsTranslations {
	return this.translations
}
