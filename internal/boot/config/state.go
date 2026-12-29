package config

import (
	"sync"
	"sync/atomic"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// configState holds the shared synchronization locks, initialization flag, and logger
// coordinated across Config and its internal sub-objects.
type configState struct {
	logger      atomic.Pointer[logger.Logger]
	lock        sync.Mutex
	initLock    sync.Mutex
	initialized atomic.Int32
}

// newConfigState constructs a configState initialized with l (if non-nil).
func newConfigState(l *logger.Logger) *configState {
	s := &configState{}
	if l != nil {
		s.logger.Store(l)
	}
	return s
}

// isInitialized reports whether InitConfig has already completed on this state.
func (this *configState) isInitialized() bool {
	return this.initialized.Load() == 1
}

// markInitialized records that configuration initialization has succeeded.
func (this *configState) markInitialized() {
	this.initialized.Store(1)
}

// markUninitialized clears the initialization flag so configuration can be mutated or reinitialized.
func (this *configState) markUninitialized() {
	this.initialized.Store(0)
}

// withMutationLock executes fn while holding lock, rejecting mutations once initialized.
func (this *configState) withMutationLock(fn func() Error) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	if this.isInitialized() {
		return NewError(initializationErrorName, "Container is already initialized")
	}
	return fn()
}

// setLogger replaces the logger if non-nil.
func (this *configState) setLogger(l *logger.Logger) {
	if l != nil {
		this.logger.Store(l)
	}
}

// getLogger returns the currently configured logger.
func (this *configState) getLogger() *logger.Logger {
	return this.logger.Load()
}
