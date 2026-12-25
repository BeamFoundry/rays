package tx

import (
	"context"
	"reflect"
	"slices"

	"github.com/timandy/routine"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

const transactionErrorName = "TransactionError"

type transactionState struct {
	err                 Error
	providers           []TransactionProvider
	beforeCommit        []func() Error
	afterCommit         []func() Error
	afterRollback       []func() Error
	beforeCommitting    bool
	committingProviders bool
	committed           bool
	rolledBack          bool
	rollingBack         bool
	ending              bool
}

// DefaultTransactionManager is the default [TransactionManager] implementation,
// coordinating goroutine-local [context.Context] and transaction state across
// multiple [TransactionProvider] ([Transactional]) instances.
type DefaultTransactionManager struct {
	Manager
	logger   Logging `@:"Inject"`
	ctxLocal routine.ThreadLocal[context.Context]
	txLocal  routine.ThreadLocal[*transactionState]
}

var _ TransactionManager = &DefaultTransactionManager{}

// New creates and initializes a new [DefaultTransactionManager].
func (this DefaultTransactionManager) New() *DefaultTransactionManager {
	this.ctxLocal = routine.NewThreadLocal[context.Context]()
	this.txLocal = routine.NewThreadLocal[*transactionState]()
	return &this
}

// SetContext binds ctx to the current goroutine (defaults to [context.Background] if nil).
//
//nolint:contextcheck // Fallback to background context when caller passes nil
func (this *DefaultTransactionManager) SetContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	this.ctxLocal.Set(ctx)
}

// GetContext returns the [context.Context] bound to the current goroutine,
// or [context.Background] if none is set.
func (this *DefaultTransactionManager) GetContext() context.Context {
	if ctx := this.ctxLocal.Get(); ctx != nil {
		return ctx
	}
	return context.Background()
}

// ClearContext resets the [context.Context] for the current goroutine back to default.
func (this *DefaultTransactionManager) ClearContext() {
	this.ctxLocal.Remove()
}

func (this *DefaultTransactionManager) restoreContext(saved context.Context) {
	if saved == nil {
		this.ctxLocal.Remove()
		return
	}
	this.ctxLocal.Set(saved)
}

// Start begins a new coordinated transaction on the current goroutine.
func (this *DefaultTransactionManager) Start() Error {
	if this.txLocal.Get() != nil {
		return NewError(transactionErrorName, "Transaction is already active")
	}
	if this.logger != nil {
		this.logger.Trace("Start Transaction", "manager", "DefaultTransactionManager")
	}
	this.txLocal.Set(&transactionState{})
	return nil
}

// IsActive returns true if a transaction is currently active on the current goroutine.
func (this *DefaultTransactionManager) IsActive() bool {
	return this.txLocal.Get() != nil
}

// Enlist registers a [TransactionProvider] in the current goroutine's active transaction
// and starts its underlying transaction if not already enlisted.
func (this *DefaultTransactionManager) Enlist(provider TransactionProvider) Error {
	if provider == nil {
		return NewError(transactionErrorName, "Cannot enlist nil TransactionProvider")
	}
	state := this.txLocal.Get()
	if state == nil {
		return NewError(transactionErrorName, "No active transaction")
	}
	if state.err != nil {
		return state.err
	}
	if state.committed || state.rolledBack || state.rollingBack || state.committingProviders {
		return NewError(transactionErrorName, "Transaction already finalized")
	}
	if slices.Contains(state.providers, provider) {
		return nil
	}

	state.providers = append(state.providers, provider)
	if err := provider.Start(); err != nil {
		this.SetError(err)
		return err
	}
	return nil
}

func (this *DefaultTransactionManager) validateHookRegistration(fn func() Error, name string) (*transactionState, Error) {
	if fn == nil {
		return nil, NewError(transactionErrorName, "Cannot register nil "+name+" callback")
	}
	state := this.txLocal.Get()
	if state == nil {
		return nil, NewError(transactionErrorName, "No active transaction")
	}
	if state.err != nil {
		return nil, state.err
	}
	if state.committed || state.rolledBack || state.rollingBack || state.committingProviders {
		return nil, NewError(transactionErrorName, "Transaction already finalized")
	}
	return state, nil
}

// BeforeCommit registers a callback to execute on the current goroutine during [DefaultTransactionManager.Commit],
// strictly before any enlisted [TransactionProvider] instances commit.
func (this *DefaultTransactionManager) BeforeCommit(fn func() Error) Error {
	state, err := this.validateHookRegistration(fn, "BeforeCommit")
	if err != nil {
		return err
	}
	state.beforeCommit = append(state.beforeCommit, fn)
	return nil
}

// AfterCommit registers a callback to execute on the current goroutine during [DefaultTransactionManager.End],
// strictly after all enlisted [TransactionProvider] instances have committed and ended and goroutine-local
// transaction state has been cleared.
func (this *DefaultTransactionManager) AfterCommit(fn func() Error) Error {
	state, err := this.validateHookRegistration(fn, "AfterCommit")
	if err != nil {
		return err
	}
	state.afterCommit = append(state.afterCommit, fn)
	return nil
}

// AfterRollback registers a callback to execute on the current goroutine during [DefaultTransactionManager.End],
// strictly after an unsuccessful transaction has finalized, all enlisted [TransactionProvider] instances have ended,
// and goroutine-local transaction state has been cleared. Rollback is best-effort and earlier providers may remain
// committed if a later provider fails during [DefaultTransactionManager.Commit].
func (this *DefaultTransactionManager) AfterRollback(fn func() Error) Error {
	state, err := this.validateHookRegistration(fn, "AfterRollback")
	if err != nil {
		return err
	}
	state.afterRollback = append(state.afterRollback, fn)
	return nil
}

// SetError records an [Error] on the current goroutine's active transaction and immediately
// triggers [TransactionProvider.Rollback] on all enlisted providers.
func (this *DefaultTransactionManager) SetError(err Error) {
	if err == nil {
		return
	}
	state := this.txLocal.Get()
	if state == nil {
		return
	}
	this.setErrorState(state, err)
}

func (this *DefaultTransactionManager) setErrorState(state *transactionState, err Error) {
	if state.err == nil {
		state.err = err
	}
	if !state.rolledBack && !state.committed && !state.rollingBack {
		//nolint:errcheck // Primary transaction error is already recorded in state.err
		this.rollbackState(state)
	}
}

// Error returns the [Error] recorded on the current goroutine's active transaction, or nil.
func (this *DefaultTransactionManager) Error() Error {
	state := this.txLocal.Get()
	if state == nil {
		return nil
	}
	return state.err
}

// Commit commits all enlisted [TransactionProvider] instances on the current goroutine.
func (this *DefaultTransactionManager) Commit() Error {
	state := this.txLocal.Get()
	if state == nil {
		return NewError(transactionErrorName, "No active transaction")
	}
	if state.err != nil {
		return state.err
	}
	if state.rolledBack {
		return NewError(transactionErrorName, "Transaction has already been rolled back")
	}
	if state.committed {
		return NewError(transactionErrorName, "Transaction has already been committed")
	}
	if state.beforeCommitting || state.committingProviders || state.rollingBack {
		return NewError(transactionErrorName, "Transaction is already finalizing")
	}

	if this.logger != nil {
		this.logger.Trace("Commit Transaction", "manager", "DefaultTransactionManager", "providers", len(state.providers))
	}

	if err := this.runBeforeCommitHooks(state); err != nil {
		return err
	}

	if err := this.commitProviders(state); err != nil {
		return err
	}

	state.committed = true
	state.afterRollback = nil
	return nil
}

func (this *DefaultTransactionManager) commitProviders(state *transactionState) Error {
	state.committingProviders = true
	savedCtx := this.ctxLocal.Get()
	defer this.restoreContext(savedCtx)
	finished := false
	defer func() {
		state.committingProviders = false
		if !finished {
			state.afterCommit = nil
			if state.err == nil {
				state.err = NewError(transactionErrorName, "Transaction commit panicked")
			}
		}
	}()

	var retErr Error
	for i, provider := range state.providers {
		err := provider.Commit()
		if err != nil {
			state.err = err
			state.afterCommit = nil
			this.rollbackRemainingProviders(state, i)
			retErr = err
			break
		}
		if state.err != nil {
			state.afterCommit = nil
			retErr = state.err
			break
		}
		if state.rolledBack {
			state.afterCommit = nil
			retErr = NewError(transactionErrorName, "Transaction has already been rolled back")
			break
		}
	}
	finished = true
	return retErr
}

func (this *DefaultTransactionManager) rollbackRemainingProviders(state *transactionState, failedIndex int) {
	state.rollingBack = true
	defer func() {
		state.rollingBack = false
		state.rolledBack = true
	}()
	for j := len(state.providers) - 1; j >= failedIndex; j-- {
		if rbErr := state.providers[j].Rollback(); rbErr != nil && this.logger != nil {
			this.logger.Error("Rollback failed after commit error", "error", rbErr.Error())
		}
	}
}

func (this *DefaultTransactionManager) runBeforeCommitHooks(state *transactionState) Error {
	state.beforeCommitting = true
	defer func() {
		state.beforeCommitting = false
	}()

	for len(state.beforeCommit) > 0 {
		hook := state.beforeCommit[0]
		state.beforeCommit[0] = nil
		state.beforeCommit = state.beforeCommit[1:]

		if hookErr := invokeHookSafely("BeforeCommit", hook); hookErr != nil {
			this.setErrorState(state, hookErr)
			return state.err
		}
		if state.err != nil {
			return state.err
		}
		if state.rolledBack {
			return NewError(transactionErrorName, "Transaction has already been rolled back")
		}
	}
	state.beforeCommit = nil
	return nil
}

// Rollback rolls back all enlisted [TransactionProvider] instances on the current goroutine.
func (this *DefaultTransactionManager) Rollback() Error {
	state := this.txLocal.Get()
	if state == nil {
		return NewError(transactionErrorName, "No active transaction")
	}
	if state.committed {
		return NewError(transactionErrorName, "Transaction has already been committed")
	}
	if state.rolledBack || state.rollingBack {
		return nil
	}
	return this.rollbackState(state)
}

func (this *DefaultTransactionManager) rollbackState(state *transactionState) Error {
	if this.logger != nil {
		this.logger.Trace("Rollback Transaction", "manager", "DefaultTransactionManager", "providers", len(state.providers))
	}
	state.beforeCommit = nil
	state.afterCommit = nil
	state.rollingBack = true
	savedCtx := this.ctxLocal.Get()
	defer this.restoreContext(savedCtx)
	defer func() {
		state.rollingBack = false
		state.rolledBack = true
	}()

	var firstErr Error
	for _, v := range slices.Backward(state.providers) {
		if err := v.Rollback(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if this.logger != nil {
				this.logger.Error("Provider rollback error", "error", err.Error())
			}
		}
	}
	if state.err == nil && firstErr != nil {
		state.err = firstErr
	}
	return firstErr
}

// End finalizes and cleans up the active transaction and all enlisted [TransactionProvider]
// instances on the current goroutine.
func (this *DefaultTransactionManager) End() {
	state := this.txLocal.Get()
	if state == nil || state.ending || state.rollingBack || state.committingProviders || state.beforeCommitting {
		return
	}
	state.ending = true
	defer func() {
		state.ending = false
	}()
	savedCtx := this.ctxLocal.Get()
	if this.logger != nil {
		this.logger.Trace("End Transaction", "manager", "DefaultTransactionManager", "providers", len(state.providers))
	}

	var firstPanic any
	if !state.committed && !state.rolledBack {
		firstPanic = this.rollbackStateSafely(state)
	}

	for _, v := range slices.Backward(state.providers) {
		if r := endProviderSafely(v); r != nil && firstPanic == nil {
			firstPanic = r
		}
	}

	committed := state.committed
	afterCommit := state.afterCommit
	afterRollback := state.afterRollback
	state.beforeCommit = nil
	state.afterCommit = nil
	state.afterRollback = nil

	this.txLocal.Remove()
	this.restoreContext(savedCtx)

	if committed {
		for _, hook := range afterCommit {
			this.runAfterHook(savedCtx, "AfterCommit", hook)
		}
	} else {
		for _, hook := range slices.Backward(afterRollback) {
			this.runAfterHook(savedCtx, "AfterRollback", hook)
		}
	}

	if firstPanic != nil {
		panic(firstPanic)
	}
}

func (this *DefaultTransactionManager) rollbackStateSafely(state *transactionState) (recovered any) {
	defer func() {
		recovered = recover()
	}()
	//nolint:errcheck // Best-effort rollback on cleanup when transaction was not finalized
	this.rollbackState(state)
	return nil
}

func endProviderSafely(provider TransactionProvider) (recovered any) {
	defer func() {
		recovered = recover()
	}()
	provider.End()
	return nil
}

func invokeHookSafely(phase string, hook func() Error) (err Error) {
	defer func() {
		if recover() != nil {
			err = NewError(transactionErrorName, phase+" hook panicked with unconvertible value")
		}
	}()
	return Try(func() {
		RaiseErr(hook())
	})
}

func isTypedNilError(err Error) bool {
	v := reflect.ValueOf(err)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return v.IsNil()
	default:
		return false
	}
}

func (this *DefaultTransactionManager) runAfterHook(savedCtx context.Context, phase string, hook func() Error) {
	defer this.restoreContext(savedCtx)
	if err := invokeHookSafely(phase, hook); err != nil {
		this.logAfterHookError(phase, err)
	}
}

func (this *DefaultTransactionManager) logAfterHookError(phase string, err Error) {
	defer func() {
		if recover() != nil {
			return
		}
	}()
	if isTypedNilError(err) {
		err = NewError(transactionErrorName, phase+" hook returned typed-nil error")
	}
	if this.logger != nil {
		this.logger.Error(phase+" hook failed", "error", err.Error())
	} else {
		err.LogError()
	}
}

// Transactional executes action inside a coordinated transaction on the current goroutine,
// committing on success or rolling back if action returns an [Error], panics, or any
// participating provider reports an error via [TransactionManager.SetError].
func (this *DefaultTransactionManager) Transactional(action func() Error) Error {
	if err := this.Start(); err != nil {
		err.LogError()
		return err
	}
	defer this.End()

	err := Try(func() {
		RaiseErr(action())
	})
	if err != nil {
		this.SetError(err)
		return err
	}
	if txErr := this.Error(); txErr != nil {
		return txErr
	}
	if commitErr := this.Commit(); commitErr != nil {
		commitErr.LogError()
		return commitErr
	}
	return nil
}
