package tx_test

import (
	"context"
	"sync"
	"testing"

	"github.com/timandy/routine"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	_ "github.com/BeamFoundry/rays"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
	. "github.com/BeamFoundry/rays/pkg/tx"
)

func TestTx(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Pkg/Tx Suite")
}

type ctxKey string

type embeddedError = Error

type panickingReportError struct {
	embeddedError
}

func (panickingReportError) Error() string   { panic("Error() formatting panic") }
func (panickingReportError) LogError(...any) { panic("LogError() reporting panic") }

var _ Error = panickingReportError{}

type panickingPlainError struct{}

func (panickingPlainError) Error() string { panic("plain error Error() panic") }

var _ error = panickingPlainError{}

type mockResource struct {
	//nolint:containedctx // Stores bound context for test verification
	ctx        context.Context
	err        Error
	name       string
	started    bool
	committed  bool
	rolledBack bool
	ended      bool
}

type mockTransactional struct {
	txManager    TransactionManager
	startErr     Error
	commitErr    Error
	commitSetErr Error
	rollbackErr  Error
	onCommit     func()
	onRollback   func()
	onEnd        func()
	local        routine.ThreadLocal[*mockResource]
	lastSession  routine.ThreadLocal[*mockResource]
	name         string
	reentrantRb  bool
}

var _ Transactional[mockResource] = &mockTransactional{}

func newMockTransactional(name string, txManager TransactionManager) *mockTransactional {
	return &mockTransactional{
		name:        name,
		txManager:   txManager,
		local:       routine.NewThreadLocal[*mockResource](),
		lastSession: routine.NewThreadLocal[*mockResource](),
	}
}

func (this *mockTransactional) Start() Error {
	if this.startErr != nil {
		return this.startErr
	}
	res := &mockResource{
		name:    this.name,
		ctx:     this.txManager.GetContext(),
		started: true,
	}
	this.local.Set(res)
	this.lastSession.Set(res)
	return nil
}

func (this *mockTransactional) Commit() Error {
	if this.onCommit != nil {
		this.onCommit()
	}
	if this.commitSetErr != nil && this.txManager != nil {
		this.txManager.SetError(this.commitSetErr)
		return nil
	}
	if this.commitErr != nil {
		return this.commitErr
	}
	if res := this.local.Get(); res != nil {
		res.committed = true
	}
	return nil
}

func (this *mockTransactional) Rollback() Error {
	if this.onRollback != nil {
		this.onRollback()
	}
	if this.reentrantRb && this.txManager != nil {
		this.txManager.SetError(NewError("ReentrantError", "reentrant SetError during Rollback"))
	}
	if this.rollbackErr != nil {
		return this.rollbackErr
	}
	if res := this.local.Get(); res != nil {
		res.rolledBack = true
	}
	return nil
}

func (this *mockTransactional) End() {
	if this.onEnd != nil {
		this.onEnd()
	}
	if res := this.local.Get(); res != nil {
		res.ended = true
	}
	this.local.Remove()
}

func (this *mockTransactional) SetError(err Error) {
	if this.txManager != nil {
		this.txManager.SetError(err)
	}
}

func (this *mockTransactional) Error() Error {
	if this.txManager != nil {
		return this.txManager.Error()
	}
	return nil
}

func (this *mockTransactional) Get() *mockResource {
	if res := this.local.Get(); res != nil {
		return res
	}
	if this.txManager != nil && this.txManager.IsActive() {
		if err := this.txManager.Enlist(this); err != nil {
			return &mockResource{
				name: this.name,
				ctx:  this.txManager.GetContext(),
				err:  err,
			}
		}
		return this.local.Get()
	}
	return &mockResource{
		name: this.name,
		ctx:  this.txManager.GetContext(),
	}
}

var _ = Describe("DefaultTransactionManager", func() {
	var (
		txMgr   TransactionManager
		sqlTx   *mockTransactional
		mongoTx *mockTransactional
	)

	BeforeEach(func() {
		GetContainer().EnableScanning()
		Expect(GetContainer().Initialize()).To(Succeed())
		txMgr = GetBeamDefaultInstance[TransactionManager]()
		sqlTx = newMockTransactional("sql", txMgr)
		mongoTx = newMockTransactional("mongo", txMgr)
	})

	AfterEach(func() {
		txMgr.End()
		txMgr.ClearContext()
	})

	Context("Goroutine-Local Context Management", func() {
		It("defaults to context.Background() and supports SetContext, GetContext, and ClearContext", func() {
			Expect(txMgr.GetContext()).To(Equal(context.Background()))

			customCtx := context.WithValue(context.Background(), ctxKey("reqID"), "12345")
			txMgr.SetContext(customCtx)
			Expect(txMgr.GetContext()).To(Equal(customCtx))
			Expect(txMgr.GetContext().Value(ctxKey("reqID"))).To(Equal("12345"))

			// Setting nil falls back to context.Background()
			//nolint:staticcheck // Intentionally testing nil context fallback
			txMgr.SetContext(nil)
			Expect(txMgr.GetContext()).To(Equal(context.Background()))

			txMgr.SetContext(customCtx)
			txMgr.ClearContext()
			Expect(txMgr.GetContext()).To(Equal(context.Background()))
		})

		It("propagates bound context to Transactional[T] providers in both non-transactional and transactional modes", func() {
			customCtx := context.WithValue(context.Background(), ctxKey("tenant"), "acme")
			txMgr.SetContext(customCtx)

			// Non-transactional Get()
			res := sqlTx.Get()
			Expect(res.started).To(BeFalse())
			Expect(res.ctx.Value(ctxKey("tenant"))).To(Equal("acme"))

			// Transactional Get()
			Expect(txMgr.Start()).To(Succeed())
			txRes := sqlTx.Get()
			Expect(txRes.started).To(BeTrue())
			Expect(txRes.ctx.Value(ctxKey("tenant"))).To(Equal("acme"))
			Expect(txMgr.Commit()).To(Succeed())
			txMgr.End()
			Expect(txRes.committed).To(BeTrue())
			Expect(txRes.ended).To(BeTrue())
		})
	})

	Context("Coordinated Multi-Provider Transactions", func() {
		It("commits all lazily enlisted Transactional[T] providers on success", func() {
			err := txMgr.Transactional(func() Error {
				s := sqlTx.Get()
				m := mongoTx.Get()
				Expect(s.started).To(BeTrue())
				Expect(m.started).To(BeTrue())
				// Second Get() reuses existing enlisted session
				Expect(sqlTx.Get()).To(BeIdenticalTo(s))
				Expect(txMgr.Enlist(sqlTx)).To(Succeed())
				return nil
			})
			Expect(err).To(Succeed())
			Expect(sqlTx.lastSession.Get().committed).To(BeTrue())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeFalse())
			Expect(sqlTx.lastSession.Get().ended).To(BeTrue())
			Expect(mongoTx.lastSession.Get().committed).To(BeTrue())
			Expect(mongoTx.lastSession.Get().rolledBack).To(BeFalse())
			Expect(mongoTx.lastSession.Get().ended).To(BeTrue())
			Expect(txMgr.IsActive()).To(BeFalse())
		})

		It("immediately rolls back all participating providers when a repository reports SetError", func() {
			repoErr := NewError("DuplicateKeyError", "unique constraint violated")

			err := txMgr.Transactional(func() Error {
				s := sqlTx.Get()
				m := mongoTx.Get()
				Expect(s.started).To(BeTrue())
				Expect(m.started).To(BeTrue())

				// Simulate Mongo repository encountering an error and reporting it to mongoTx
				mongoTx.SetError(repoErr)

				// Both providers must already be rolled back immediately!
				Expect(s.rolledBack).To(BeTrue())
				Expect(m.rolledBack).To(BeTrue())
				Expect(mongoTx.Error()).To(Equal(repoErr))
				Expect(sqlTx.Error()).To(Equal(repoErr))

				// Even if the closure ignores the error and returns nil, Transactional must fail with repoErr
				return nil
			})

			Expect(err).To(Equal(repoErr))
			Expect(sqlTx.lastSession.Get().committed).To(BeFalse())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(sqlTx.lastSession.Get().ended).To(BeTrue())
			Expect(mongoTx.lastSession.Get().committed).To(BeFalse())
			Expect(mongoTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(mongoTx.lastSession.Get().ended).To(BeTrue())
		})

		It("fails closed when a previously unenlisted provider is accessed after SetError in the same Transactional action", func() {
			sqlErr := NewError("SqlError", "constraint violation")
			var lateMongoRes *mockResource

			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				sqlTx.SetError(sqlErr)

				// Transaction has not ended yet, so IsActive() must remain true and lazy Get() must fail via Enlist
				Expect(txMgr.IsActive()).To(BeTrue())
				lateMongoRes = mongoTx.Get()
				return nil
			})

			Expect(err).To(Equal(sqlErr))
			Expect(lateMongoRes).NotTo(BeNil())
			Expect(lateMongoRes.started).To(BeFalse())
			Expect(lateMongoRes.err).To(Equal(sqlErr))
			Expect(mongoTx.lastSession.Get()).To(BeNil())
			Expect(txMgr.IsActive()).To(BeFalse())
		})

		It("rolls back all participating providers when Transactional closure returns an Error or panics", func() {
			actionErr := NewError("BusinessError", "insufficient funds")
			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				_ = mongoTx.Get()
				return actionErr
			})
			Expect(err).To(Equal(actionErr))
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(mongoTx.lastSession.Get().rolledBack).To(BeTrue())

			// Panic inside closure
			panicErr := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				RaiseErr(NewError("PanicError", "unexpected failure"))
				return nil
			})
			Expect(panicErr).To(HaveOccurred())
			Expect(panicErr.Name()).To(Equal("PanicError"))
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
		})

		It("rolls back already-enlisted providers if a subsequent provider fails to Start during Enlist", func() {
			mongoTx.startErr = NewError("MongoStartError", "session pool exhausted")

			Expect(txMgr.Start()).To(Succeed())
			s := sqlTx.Get()
			Expect(s.started).To(BeTrue())

			// Enlisting mongoTx fails and must immediately roll back sqlTx
			enlistErr := txMgr.Enlist(mongoTx)
			Expect(enlistErr).To(Equal(mongoTx.startErr))
			Expect(s.rolledBack).To(BeTrue())
			Expect(txMgr.Error()).To(Equal(mongoTx.startErr))

			// Subsequent Enlist or Commit returns the recorded error
			thirdTx := newMockTransactional("redis", txMgr)
			Expect(txMgr.Enlist(thirdTx)).To(Equal(mongoTx.startErr))
			Expect(txMgr.Commit()).To(Equal(mongoTx.startErr))

			txMgr.End()
			Expect(s.ended).To(BeTrue())
		})

		It("rolls back the failing provider and remaining uncommitted providers if a provider fails during Commit", func() {
			firstTx := newMockTransactional("first", txMgr)
			sqlTx.commitErr = NewError("SqlCommitError", "deadlock on commit")

			err := txMgr.Transactional(func() Error {
				_ = firstTx.Get()
				_ = sqlTx.Get()
				_ = mongoTx.Get()
				return nil
			})
			Expect(err).To(Equal(sqlTx.commitErr))
			Expect(firstTx.lastSession.Get().committed).To(BeTrue())
			Expect(firstTx.lastSession.Get().rolledBack).To(BeFalse())
			Expect(sqlTx.lastSession.Get().committed).To(BeFalse())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(mongoTx.lastSession.Get().committed).To(BeFalse())
			Expect(mongoTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(mongoTx.lastSession.Get().ended).To(BeTrue())

			// Provider calls SetError during Commit() and returns nil
			sqlTx.commitErr = nil
			sqlTx.commitSetErr = NewError("SqlCommitSetError", "reported via SetError during Commit")
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				_ = mongoTx.Get()
				return nil
			})
			Expect(err).To(Equal(sqlTx.commitSetErr))
			Expect(sqlTx.lastSession.Get().committed).To(BeFalse())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(mongoTx.lastSession.Get().committed).To(BeFalse())
			Expect(mongoTx.lastSession.Get().rolledBack).To(BeTrue())
		})

		It("automatically rolls back uncommitted transactions when End() is called directly", func() {
			Expect(txMgr.Start()).To(Succeed())
			s := sqlTx.Get()
			Expect(s.started).To(BeTrue())

			// Calling End() without Commit() or Rollback() must roll back s
			txMgr.End()
			Expect(s.rolledBack).To(BeTrue())
			Expect(s.ended).To(BeTrue())
			Expect(txMgr.IsActive()).To(BeFalse())
		})
	})

	Context("Edge Cases and Error Handling", func() {
		It("handles nil logger, inactive state errors, double Start, double Commit/Rollback, and provider rollback errors", func() {
			nilLoggerMgr := DefaultTransactionManager{}.New()
			Expect(nilLoggerMgr.IsActive()).To(BeFalse())
			Expect(nilLoggerMgr.Error()).To(Succeed())

			// Operations when no transaction is active
			Expect(nilLoggerMgr.Enlist(sqlTx)).To(HaveOccurred())
			Expect(nilLoggerMgr.Commit()).To(HaveOccurred())
			Expect(nilLoggerMgr.Rollback()).To(HaveOccurred())
			nilLoggerMgr.SetError(NewError("Ignored", "no active tx"))
			nilLoggerMgr.SetError(nil)
			nilLoggerMgr.End()

			// Start and double Start
			Expect(txMgr.Start()).To(Succeed())
			Expect(txMgr.Start()).To(HaveOccurred())
			Expect(txMgr.Transactional(func() Error { return nil })).To(HaveOccurred())

			// Enlist nil provider
			Expect(txMgr.Enlist(nil)).To(HaveOccurred())
			txMgr.SetError(nil)

			// Commit then double Commit / Rollback / Enlist on finalized tx
			_ = sqlTx.Get()
			Expect(txMgr.Commit()).To(Succeed())
			Expect(txMgr.Commit()).To(HaveOccurred())
			Expect(txMgr.Rollback()).To(HaveOccurred())
			Expect(txMgr.Enlist(mongoTx)).To(HaveOccurred())
			txMgr.End()

			// Manual Rollback then Commit / Enlist / idempotent Rollback
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.Rollback()).To(Succeed())
			Expect(txMgr.Rollback()).To(Succeed())
			Expect(txMgr.Commit()).To(HaveOccurred())
			Expect(txMgr.Enlist(mongoTx)).To(HaveOccurred())
			txMgr.End()

			// Provider Rollback returning an error
			sqlTx.rollbackErr = NewError("RollbackFailed", "connection lost")
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			rbErr := txMgr.Rollback()
			Expect(rbErr).To(Equal(sqlTx.rollbackErr))
			Expect(txMgr.Error()).To(Equal(sqlTx.rollbackErr))
			txMgr.End()

			// Re-entrant SetError during Rollback does not infinitely recurse
			sqlTx.rollbackErr = nil
			sqlTx.reentrantRb = true
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.Rollback()).To(Succeed())
			Expect(txMgr.Error().Name()).To(Equal("ReentrantError"))
			txMgr.End()

			// Commit failure when remaining provider also fails Rollback
			sqlTx.rollbackErr = nil
			sqlTx.reentrantRb = false
			sqlTx.commitErr = NewError("CommitFailed", "disk full")
			mongoTx.rollbackErr = NewError("MongoRbFailed", "network error")
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			_ = mongoTx.Get()
			Expect(txMgr.Commit()).To(Equal(sqlTx.commitErr))
			txMgr.End()
		})

		It("isolates transaction state and context across concurrent goroutines", func() {
			const workers = 10
			var wg sync.WaitGroup
			wg.Add(workers)

			for i := range workers {
				go func(id int) {
					defer GinkgoRecover()
					defer wg.Done()

					ctx := context.WithValue(context.Background(), ctxKey("worker"), id)
					txMgr.SetContext(ctx)
					defer txMgr.ClearContext()

					err := txMgr.Transactional(func() Error {
						s := sqlTx.Get()
						m := mongoTx.Get()
						Expect(s.ctx.Value(ctxKey("worker"))).To(Equal(id))
						Expect(m.ctx.Value(ctxKey("worker"))).To(Equal(id))
						if id%2 == 1 {
							sqlTx.SetError(NewError("OddWorkerError", "rollback odd worker"))
						}
						return nil
					})

					if id%2 == 1 {
						Expect(err).To(HaveOccurred())
					} else {
						Expect(err).To(Succeed())
					}
				}(i)
			}

			wg.Wait()
		})
	})

	Context("Lifecycle Hooks (BeforeCommit, AfterCommit, AfterRollback)", func() {
		It("rejects invalid hook registrations (nil callback, inactive, errored, finalized, or mid-finalization)", func() {
			noop := func() Error { return nil }

			// No active transaction
			Expect(txMgr.BeforeCommit(noop)).To(HaveOccurred())
			Expect(txMgr.AfterCommit(noop)).To(HaveOccurred())
			Expect(txMgr.AfterRollback(noop)).To(HaveOccurred())

			// Nil callbacks
			Expect(txMgr.Start()).To(Succeed())
			Expect(txMgr.BeforeCommit(nil)).To(HaveOccurred())
			Expect(txMgr.AfterCommit(nil)).To(HaveOccurred())
			Expect(txMgr.AfterRollback(nil)).To(HaveOccurred())

			// Finalized (committed) before End(): IsActive stays true until End() so lazy providers fail closed
			_ = sqlTx.Get()
			Expect(txMgr.Commit()).To(Succeed())
			Expect(txMgr.IsActive()).To(BeTrue())
			Expect(txMgr.BeforeCommit(noop)).To(HaveOccurred())
			Expect(txMgr.AfterCommit(noop)).To(HaveOccurred())
			Expect(txMgr.AfterRollback(noop)).To(HaveOccurred())
			txMgr.End()
			Expect(txMgr.IsActive()).To(BeFalse())

			// Finalized (rolled back) before End(): IsActive stays true until End() so lazy providers fail closed
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.Rollback()).To(Succeed())
			Expect(txMgr.IsActive()).To(BeTrue())
			Expect(txMgr.BeforeCommit(noop)).To(HaveOccurred())
			Expect(txMgr.AfterCommit(noop)).To(HaveOccurred())
			Expect(txMgr.AfterRollback(noop)).To(HaveOccurred())
			txMgr.End()
			Expect(txMgr.IsActive()).To(BeFalse())

			// Errored transaction returns recorded error and keeps IsActive true until End()
			txErr := NewError("TxHookErr", "already errored")
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			txMgr.SetError(txErr)
			Expect(txMgr.IsActive()).To(BeTrue())
			Expect(txMgr.BeforeCommit(noop)).To(Equal(txErr))
			Expect(txMgr.AfterCommit(noop)).To(Equal(txErr))
			Expect(txMgr.AfterRollback(noop)).To(Equal(txErr))
			txMgr.End()
			Expect(txMgr.IsActive()).To(BeFalse())

			// Mid-provider Commit() and mid-Rollback() reject registration, Enlist, and re-entrant Commit
			var commitChecksRan, rollbackChecksRan bool
			sqlTx.onCommit = func() {
				commitChecksRan = true
				Expect(txMgr.IsActive()).To(BeTrue())
				Expect(txMgr.Enlist(mongoTx)).To(HaveOccurred())
				Expect(txMgr.BeforeCommit(noop)).To(HaveOccurred())
				Expect(txMgr.AfterCommit(noop)).To(HaveOccurred())
				Expect(txMgr.AfterRollback(noop)).To(HaveOccurred())
				Expect(txMgr.Commit()).To(HaveOccurred())
			}
			Expect(txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				return nil
			})).To(Succeed())
			Expect(commitChecksRan).To(BeTrue())
			sqlTx.onCommit = nil

			sqlTx.onRollback = func() {
				rollbackChecksRan = true
				Expect(txMgr.IsActive()).To(BeTrue())
				Expect(txMgr.Enlist(mongoTx)).To(HaveOccurred())
				Expect(txMgr.BeforeCommit(noop)).To(HaveOccurred())
				Expect(txMgr.AfterCommit(noop)).To(HaveOccurred())
				Expect(txMgr.AfterRollback(noop)).To(HaveOccurred())
				Expect(txMgr.Commit()).To(HaveOccurred())
			}
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.Rollback()).To(Succeed())
			txMgr.End()
			Expect(rollbackChecksRan).To(BeTrue())
			sqlTx.onRollback = nil
		})

		It("runs BeforeCommit FIFO before providers commit, and AfterCommit FIFO after providers commit and end", func() {
			var events []string
			customCtx := context.WithValue(context.Background(), ctxKey("req"), "order-1")
			txMgr.SetContext(customCtx)

			sqlTx.onCommit = func() { events = append(events, "sql-commit") }
			sqlTx.onEnd = func() { events = append(events, "sql-end") }
			mongoTx.onCommit = func() { events = append(events, "mongo-commit") }
			mongoTx.onEnd = func() { events = append(events, "mongo-end") }

			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.BeforeCommit(func() Error {
					events = append(events, "before-1")
					Expect(txMgr.IsActive()).To(BeTrue())
					Expect(txMgr.GetContext()).To(Equal(customCtx))
					// Re-entrant Commit inside BeforeCommit must fail safely
					Expect(txMgr.Commit()).To(HaveOccurred())
					// Dynamically enlist another provider and register more hooks during BeforeCommit
					_ = mongoTx.Get()
					Expect(txMgr.BeforeCommit(func() Error {
						events = append(events, "before-3-dynamic")
						return nil
					})).To(Succeed())
					Expect(txMgr.AfterCommit(func() Error {
						events = append(events, "after-commit-2-dynamic")
						return nil
					})).To(Succeed())
					return nil
				})).To(Succeed())

				Expect(txMgr.BeforeCommit(func() Error {
					events = append(events, "before-2")
					return nil
				})).To(Succeed())

				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-1")
					Expect(txMgr.IsActive()).To(BeFalse())
					Expect(txMgr.GetContext()).To(Equal(customCtx))
					return nil
				})).To(Succeed())

				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rollback-unexpected")
					return nil
				})).To(Succeed())

				return nil
			})

			Expect(err).To(Succeed())
			Expect(events).To(Equal([]string{
				"before-1",
				"before-2",
				"before-3-dynamic",
				"sql-commit",
				"mongo-commit",
				"mongo-end",
				"sql-end",
				"after-commit-1",
				"after-commit-2-dynamic",
			}))
		})

		It("runs AfterCommit during End() in manual mode and allows repo reads and nested Transactional() inside AfterCommit and AfterRollback", func() {
			customCtx := context.WithValue(context.Background(), ctxKey("trace"), "t-42")
			txMgr.SetContext(customCtx)

			var afterCommitRan, nestedHookRan bool
			var initialSession *mockResource

			Expect(txMgr.Start()).To(Succeed())
			initialSession = sqlTx.Get()
			Expect(txMgr.AfterCommit(func() Error {
				afterCommitRan = true
				Expect(txMgr.IsActive()).To(BeFalse())
				Expect(txMgr.GetContext()).To(Equal(customCtx))

				// Provider has already ended, so Get() returns a fresh non-transactional resource
				fresh := sqlTx.Get()
				Expect(fresh).NotTo(BeIdenticalTo(initialSession))
				Expect(fresh.started).To(BeFalse())
				Expect(fresh.ctx).To(Equal(customCtx))

				// Starting a brand-new transaction inside AfterCommit succeeds cleanly
				return txMgr.Transactional(func() Error {
					nested := sqlTx.Get()
					Expect(nested.started).To(BeTrue())
					Expect(nested).NotTo(BeIdenticalTo(initialSession))
					return txMgr.AfterCommit(func() Error {
						nestedHookRan = true
						return nil
					})
				})
			})).To(Succeed())

			Expect(txMgr.Commit()).To(Succeed())
			Expect(afterCommitRan).To(BeFalse())
			Expect(txMgr.IsActive()).To(BeTrue())

			txMgr.End()
			Expect(txMgr.IsActive()).To(BeFalse())
			Expect(afterCommitRan).To(BeTrue())
			Expect(nestedHookRan).To(BeTrue())

			// Also verify zero-provider transaction runs BeforeCommit and AfterCommit
			var zeroProviderEvents []string
			Expect(txMgr.Transactional(func() Error {
				Expect(txMgr.BeforeCommit(func() Error {
					zeroProviderEvents = append(zeroProviderEvents, "before")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					zeroProviderEvents = append(zeroProviderEvents, "after")
					return nil
				})).To(Succeed())
				return nil
			})).To(Succeed())
			Expect(zeroProviderEvents).To(Equal([]string{"before", "after"}))

			// Verify nested Transactional() and fresh repo read also work inside AfterRollback
			var afterRollbackNestedRan bool
			Expect(txMgr.Start()).To(Succeed())
			rbInitial := sqlTx.Get()
			Expect(txMgr.AfterRollback(func() Error {
				Expect(txMgr.IsActive()).To(BeFalse())
				Expect(txMgr.GetContext()).To(Equal(customCtx))
				fresh := sqlTx.Get()
				Expect(fresh).NotTo(BeIdenticalTo(rbInitial))
				Expect(fresh.started).To(BeFalse())
				return txMgr.Transactional(func() Error {
					afterRollbackNestedRan = true
					_ = mongoTx.Get()
					return nil
				})
			})).To(Succeed())
			Expect(txMgr.Rollback()).To(Succeed())
			txMgr.End()
			Expect(afterRollbackNestedRan).To(BeTrue())
		})

		It("aborts Commit and runs AfterRollback LIFO when BeforeCommit fails, panics, calls SetError, or calls Rollback", func() {
			// 1. BeforeCommit returns an Error
			beforeErr := NewError("BeforeCommitError", "validation failed")
			var events []string
			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.BeforeCommit(func() Error {
					events = append(events, "before-1-fail")
					return beforeErr
				})).To(Succeed())
				Expect(txMgr.BeforeCommit(func() Error {
					events = append(events, "before-2-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rb-1")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rb-2")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(Equal(beforeErr))
			Expect(sqlTx.lastSession.Get().committed).To(BeFalse())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(events).To(Equal([]string{"before-1-fail", "after-rb-2", "after-rb-1"}))

			// 2. BeforeCommit panics
			events = nil
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.BeforeCommit(func() Error {
					panic("boom in beforeCommit")
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rb")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(HaveOccurred())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(events).To(Equal([]string{"after-rb"}))

			// 3. BeforeCommit calls SetError and returns nil
			setErr := NewError("BeforeCommitSetError", "marked failed")
			events = nil
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.BeforeCommit(func() Error {
					txMgr.SetError(setErr)
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rb")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(Equal(setErr))
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(events).To(Equal([]string{"after-rb"}))

			// 4. BeforeCommit calls Rollback() directly and returns nil
			events = nil
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.BeforeCommit(func() Error {
					return txMgr.Rollback()
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rb")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(HaveOccurred())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(events).To(Equal([]string{"after-rb"}))

			// 5. BeforeCommit panics with an unconvertible plain error -> records failure, rolls back, and rejects Commit retry
			events = nil
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.BeforeCommit(func() Error {
				panic(panickingPlainError{})
			})).To(Succeed())
			Expect(txMgr.AfterCommit(func() Error {
				events = append(events, "after-commit-skipped")
				return nil
			})).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				events = append(events, "after-rb-plain-panic")
				return nil
			})).To(Succeed())
			firstCommitErr := txMgr.Commit()
			Expect(firstCommitErr).To(HaveOccurred())
			Expect(txMgr.Commit()).To(Equal(firstCommitErr))
			Expect(sqlTx.lastSession.Get().committed).To(BeFalse())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			txMgr.End()
			Expect(events).To(Equal([]string{"after-rb-plain-panic"}))
		})

		It("discards AfterCommit and runs AfterRollback LIFO on Rollback, SetError, provider Commit failure, action error/panic, and uncommitted End()", func() {
			// 1. SetError mid-transaction: AfterRollback must wait until End()
			var events []string
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.AfterCommit(func() Error {
				events = append(events, "after-commit-skipped")
				return nil
			})).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				events = append(events, "rb-1")
				return nil
			})).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				events = append(events, "rb-2")
				return nil
			})).To(Succeed())
			txMgr.SetError(NewError("MidTxErr", "failed"))
			Expect(events).To(BeEmpty())
			txMgr.End()
			Expect(events).To(Equal([]string{"rb-2", "rb-1"}))

			// 2. Provider Commit() failure (returned error)
			events = nil
			mongoTx.commitErr = NewError("MongoCommitErr", "commit failed")
			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				_ = mongoTx.Get()
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "rb-commit-fail")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(Equal(mongoTx.commitErr))
			Expect(events).To(Equal([]string{"rb-commit-fail"}))
			mongoTx.commitErr = nil

			// 3. Provider Commit() calls SetError and returns nil
			events = nil
			sqlTx.commitSetErr = NewError("SqlCommitSetErr", "set error in commit")
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "rb-commit-seterr")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(Equal(sqlTx.commitSetErr))
			Expect(events).To(Equal([]string{"rb-commit-seterr"}))
			sqlTx.commitSetErr = nil

			// 4. Transactional action error & panic
			events = nil
			actionErr := NewError("ActionErr", "failed action")
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "rb-action-err")
					return nil
				})).To(Succeed())
				return actionErr
			})
			Expect(err).To(Equal(actionErr))
			Expect(events).To(Equal([]string{"rb-action-err"}))

			events = nil
			err = txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-skipped")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "rb-action-panic")
					return nil
				})).To(Succeed())
				panic("action panic")
			})
			Expect(err).To(HaveOccurred())
			Expect(events).To(Equal([]string{"rb-action-panic"}))

			// 5. Manual Start() followed by End() without Commit() or Rollback()
			events = nil
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.AfterCommit(func() Error {
				events = append(events, "after-commit-skipped")
				return nil
			})).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				events = append(events, "rb-uncommitted-end")
				return nil
			})).To(Succeed())
			txMgr.End()
			Expect(events).To(Equal([]string{"rb-uncommitted-end"}))
		})

		It("isolates errors and panics across AfterCommit and AfterRollback hooks both with and without logger", func() {
			for _, mgr := range []TransactionManager{txMgr, DefaultTransactionManager{}.New()} {
				// AfterCommit isolation (FIFO)
				var commitRan []string
				err := mgr.Transactional(func() Error {
					Expect(mgr.AfterCommit(func() Error {
						commitRan = append(commitRan, "c1-err")
						return NewError("HookErr", "hook 1 error")
					})).To(Succeed())
					Expect(mgr.AfterCommit(func() Error {
						commitRan = append(commitRan, "c2-panic")
						panic("hook 2 panic")
					})).To(Succeed())
					Expect(mgr.AfterCommit(func() Error {
						commitRan = append(commitRan, "c3-ok")
						return nil
					})).To(Succeed())
					return nil
				})
				Expect(err).To(Succeed())
				Expect(commitRan).To(Equal([]string{"c1-err", "c2-panic", "c3-ok"}))

				// AfterRollback isolation (LIFO)
				var rbRan []string
				Expect(mgr.Start()).To(Succeed())
				Expect(mgr.AfterRollback(func() Error {
					rbRan = append(rbRan, "r1-ok")
					return nil
				})).To(Succeed())
				Expect(mgr.AfterRollback(func() Error {
					rbRan = append(rbRan, "r2-panic")
					panic("rb hook 2 panic")
				})).To(Succeed())
				Expect(mgr.AfterRollback(func() Error {
					rbRan = append(rbRan, "r3-err")
					return NewError("RbHookErr", "rb hook 3 error")
				})).To(Succeed())
				Expect(mgr.Rollback()).To(Succeed())
				mgr.End()
				Expect(rbRan).To(Equal([]string{"r3-err", "r2-panic", "r1-ok"}))
			}
		})

		It("handles typed-nil Error returns and reporting panics inside AfterCommit hooks with and without logger", func() {
			for _, mgr := range []TransactionManager{txMgr, DefaultTransactionManager{}.New()} {
				var ran []string
				err := mgr.Transactional(func() Error {
					Expect(mgr.AfterCommit(func() Error {
						ran = append(ran, "typed-nil")
						var typedNil *DefaultError
						return typedNil
					})).To(Succeed())
					Expect(mgr.AfterCommit(func() Error {
						ran = append(ran, "panicking-report")
						return panickingReportError{}
					})).To(Succeed())
					Expect(mgr.AfterCommit(func() Error {
						ran = append(ran, "panicking-plain-error")
						panic(panickingPlainError{})
					})).To(Succeed())
					Expect(mgr.AfterCommit(func() Error {
						ran = append(ran, "after-all")
						return nil
					})).To(Succeed())
					return nil
				})
				Expect(err).To(Succeed())
				Expect(ran).To(Equal([]string{"typed-nil", "panicking-report", "panicking-plain-error", "after-all"}))
			}
		})

		It("resets finalization guards on panic so End() can clean up after Commit(), commit-error Rollback(), or auto-rollback panics", func() {
			// 1. Provider Commit() panics -> deferred End() still rolls back, ends providers, clears txLocal, and runs AfterRollback
			var rbHookRan bool
			sqlTx.onCommit = func() { panic("commit panic") }
			Expect(func() {
				Expect(txMgr.Transactional(func() Error {
					_ = sqlTx.Get()
					Expect(txMgr.AfterRollback(func() Error {
						rbHookRan = true
						return nil
					})).To(Succeed())
					return nil
				})).To(Succeed())
			}).To(PanicWith("commit panic"))
			sqlTx.onCommit = nil
			Expect(txMgr.IsActive()).To(BeFalse())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(sqlTx.lastSession.Get().ended).To(BeTrue())
			Expect(rbHookRan).To(BeTrue())

			// 2. Provider Rollback() panics during commit-error rollback -> deferred End() still ends providers and runs AfterRollback
			rbHookRan = false
			sqlTx.commitErr = NewError("SqlCommitErr", "commit failed")
			mongoTx.onRollback = func() { panic("commit-error rollback panic") }
			Expect(func() {
				Expect(txMgr.Transactional(func() Error {
					_ = sqlTx.Get()
					_ = mongoTx.Get()
					Expect(txMgr.AfterRollback(func() Error {
						rbHookRan = true
						return nil
					})).To(Succeed())
					return nil
				})).To(Succeed())
			}).To(PanicWith("commit-error rollback panic"))
			sqlTx.commitErr = nil
			mongoTx.onRollback = nil
			Expect(txMgr.IsActive()).To(BeFalse())
			Expect(sqlTx.lastSession.Get().ended).To(BeTrue())
			Expect(mongoTx.lastSession.Get().ended).To(BeTrue())
			Expect(rbHookRan).To(BeTrue())

			// 3. Provider Rollback() panics during End() auto-rollback -> End() still ends providers, clears txLocal, runs AfterRollback, and re-panics
			rbHookRan = false
			sqlTx.onRollback = func() { panic("auto-rollback panic") }
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.AfterRollback(func() Error {
				rbHookRan = true
				Expect(txMgr.IsActive()).To(BeFalse())
				return nil
			})).To(Succeed())
			Expect(func() { txMgr.End() }).To(PanicWith("auto-rollback panic"))
			sqlTx.onRollback = nil

			Expect(txMgr.IsActive()).To(BeFalse())
			Expect(sqlTx.lastSession.Get().ended).To(BeTrue())
			Expect(rbHookRan).To(BeTrue())

			// Nested Start()+defer End() inside hook #1 whose auto-rollback panics must not leak active tx into hook #2
			var siblingHookRan bool
			Expect(txMgr.Transactional(func() Error {
				Expect(txMgr.AfterCommit(func() Error {
					sqlTx.onRollback = func() { panic("nested auto-rollback panic") }
					defer func() { sqlTx.onRollback = nil }()
					Expect(txMgr.Start()).To(Succeed())
					defer txMgr.End()
					_ = sqlTx.Get()
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					Expect(txMgr.IsActive()).To(BeFalse())
					return txMgr.Transactional(func() Error {
						siblingHookRan = true
						_ = sqlTx.Get()
						return nil
					})
				})).To(Succeed())
				return nil
			})).To(Succeed())
			Expect(siblingHookRan).To(BeTrue())

			// 4. Manual caller recovers a provider Commit() panic before End() -> retry Commit/Enlist/hooks must be rejected
			var sqlCommitCount int
			var commitHookRan, manualRbHookRan bool
			sqlTx.onCommit = func() { sqlCommitCount++ }
			mongoTx.onCommit = func() { panic("mongo commit panic") }

			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			_ = mongoTx.Get()
			Expect(txMgr.AfterCommit(func() Error {
				commitHookRan = true
				return nil
			})).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				manualRbHookRan = true
				return nil
			})).To(Succeed())

			Expect(func() {
				Expect(txMgr.Commit()).To(Succeed())
			}).To(PanicWith("mongo commit panic"))
			mongoTx.onCommit = nil

			Expect(sqlCommitCount).To(Equal(1))
			Expect(txMgr.Error()).To(HaveOccurred())
			// Retrying Commit, Enlist, or hook registration before End() must fail with the recorded error
			thirdTx := newMockTransactional("redis", txMgr)
			Expect(txMgr.Commit()).To(Equal(txMgr.Error()))
			Expect(sqlCommitCount).To(Equal(1))
			Expect(txMgr.Enlist(thirdTx)).To(Equal(txMgr.Error()))
			Expect(txMgr.BeforeCommit(func() Error { return nil })).To(Equal(txMgr.Error()))
			Expect(txMgr.AfterCommit(func() Error { return nil })).To(Equal(txMgr.Error()))
			Expect(txMgr.AfterRollback(func() Error { return nil })).To(Equal(txMgr.Error()))
			sqlTx.onCommit = nil

			// Cleanup via End() succeeds, discards AfterCommit, and dispatches AfterRollback
			txMgr.End()
			Expect(txMgr.IsActive()).To(BeFalse())
			Expect(commitHookRan).To(BeFalse())
			Expect(manualRbHookRan).To(BeTrue())
		})

		It("aborts Commit and runs AfterRollback if a provider calls Rollback() during Commit() and returns nil", func() {
			var events []string
			sqlTx.onCommit = func() {
				events = append(events, "sql-commit-rollback")
				Expect(txMgr.Rollback()).To(Succeed())
			}
			mongoTx.onCommit = func() {
				events = append(events, "mongo-commit-unexpected")
			}

			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				_ = mongoTx.Get()
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit-unexpected")
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterRollback(func() Error {
					events = append(events, "after-rollback")
					return nil
				})).To(Succeed())
				return nil
			})

			Expect(err).To(HaveOccurred())
			Expect(sqlTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(mongoTx.lastSession.Get().committed).To(BeFalse())
			Expect(mongoTx.lastSession.Get().rolledBack).To(BeTrue())
			Expect(events).To(Equal([]string{"sql-commit-rollback", "after-rollback"}))
		})

		It("ignores re-entrant End() calls from BeforeCommit and provider Commit, Rollback, and End methods", func() {
			// Re-entrant End() during BeforeCommit, provider Commit, and provider End
			var events []string
			sqlTx.onCommit = func() {
				events = append(events, "sql-commit")
				txMgr.End()
			}
			mongoTx.onEnd = func() {
				events = append(events, "mongo-end")
				txMgr.End()
			}
			sqlTx.onEnd = func() {
				events = append(events, "sql-end")
				txMgr.End()
			}

			err := txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				_ = mongoTx.Get()
				Expect(txMgr.BeforeCommit(func() Error {
					events = append(events, "before-commit")
					txMgr.End()
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					events = append(events, "after-commit")
					return nil
				})).To(Succeed())
				return nil
			})
			Expect(err).To(Succeed())
			Expect(events).To(Equal([]string{
				"before-commit",
				"sql-commit",
				"mongo-end",
				"sql-end",
				"after-commit",
			}))

			// Re-entrant End() during provider Rollback must not dispatch AfterRollback early
			events = nil
			sqlTx.onCommit = nil
			mongoTx.onEnd = func() { events = append(events, "mongo-end") }
			sqlTx.onEnd = func() { events = append(events, "sql-end") }
			mongoTx.onRollback = func() {
				events = append(events, "mongo-rb")
				txMgr.End()
			}
			sqlTx.onRollback = func() {
				events = append(events, "sql-rb")
			}

			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			_ = mongoTx.Get()
			Expect(txMgr.AfterRollback(func() Error {
				events = append(events, "after-rollback")
				return nil
			})).To(Succeed())
			Expect(txMgr.Rollback()).To(Succeed())
			Expect(events).To(Equal([]string{"mongo-rb", "sql-rb"}))
			txMgr.End()
			Expect(events).To(Equal([]string{"mongo-rb", "sql-rb", "mongo-end", "sql-end", "after-rollback"}))
		})

		It("ends all providers, clears txLocal, runs outcome hooks, and re-raises the first panic if provider End() panics", func() {
			var events []string
			mongoTx.onEnd = func() {
				events = append(events, "mongo-end-panic")
				panic("mongo end panic")
			}
			sqlTx.onEnd = func() {
				events = append(events, "sql-end-panic")
				panic("sql end panic")
			}

			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			_ = mongoTx.Get()
			Expect(txMgr.AfterCommit(func() Error {
				events = append(events, "after-commit")
				Expect(txMgr.IsActive()).To(BeFalse())
				return nil
			})).To(Succeed())
			Expect(txMgr.Commit()).To(Succeed())

			Expect(func() { txMgr.End() }).To(PanicWith("mongo end panic"))
			Expect(txMgr.IsActive()).To(BeFalse())
			Expect(events).To(Equal([]string{"mongo-end-panic", "sql-end-panic", "after-commit"}))
			// Clean up mock ThreadLocals left populated because onEnd panicked before mock End() called local.Remove()
			sqlTx.local.Remove()
			mongoTx.local.Remove()

			// Nested Transactional() inside hook #1 whose provider End() panics must not leak tx state into hook #2
			sqlTx.onEnd = nil
			mongoTx.onEnd = nil
			var hook2Ran bool
			Expect(txMgr.Transactional(func() Error {
				Expect(txMgr.AfterCommit(func() Error {
					mongoTx.onEnd = func() { panic("nested mongo end panic") }
					defer func() { mongoTx.onEnd = nil }()
					return txMgr.Transactional(func() Error {
						_ = sqlTx.Get()
						_ = mongoTx.Get()
						return nil
					})
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					Expect(txMgr.IsActive()).To(BeFalse())
					Expect(sqlTx.local.Get()).To(BeNil())
					return txMgr.Transactional(func() Error {
						hook2Ran = true
						_ = sqlTx.Get()
						return nil
					})
				})).To(Succeed())
				return nil
			})).To(Succeed())
			Expect(hook2Ran).To(BeTrue())
		})

		It("scopes and restores GetContext across independent AfterCommit and AfterRollback hooks", func() {
			// 1. Bound context is preserved across provider Commit()/Rollback()/End() and across hooks even when provider or hook #1 mutates context
			outerCtx := context.WithValue(context.Background(), ctxKey("req"), "outer")
			innerCtx := context.WithValue(context.Background(), ctxKey("req"), "inner")
			txMgr.SetContext(outerCtx)

			sqlTx.onCommit = func() {
				txMgr.SetContext(innerCtx)
			}
			sqlTx.onEnd = func() {
				txMgr.ClearContext()
			}
			var hook1Ctx, hook2Ctx context.Context
			Expect(txMgr.Transactional(func() Error {
				_ = sqlTx.Get()
				Expect(txMgr.AfterCommit(func() Error {
					hook1Ctx = txMgr.GetContext()
					txMgr.SetContext(innerCtx)
					defer txMgr.ClearContext()
					Expect(txMgr.GetContext()).To(Equal(innerCtx))
					return nil
				})).To(Succeed())
				Expect(txMgr.AfterCommit(func() Error {
					hook2Ctx = txMgr.GetContext()
					return nil
				})).To(Succeed())
				return nil
			})).To(Succeed())
			sqlTx.onCommit = nil
			sqlTx.onEnd = nil
			Expect(hook1Ctx).To(Equal(outerCtx))
			Expect(hook2Ctx).To(Equal(outerCtx))
			Expect(txMgr.GetContext()).To(Equal(outerCtx))

			// Explicit Rollback() whose provider clears context must also preserve outerCtx for AfterRollback and caller
			var rbOuterCtx context.Context
			sqlTx.onRollback = func() {
				txMgr.ClearContext()
			}
			Expect(txMgr.Start()).To(Succeed())
			_ = sqlTx.Get()
			Expect(txMgr.AfterRollback(func() Error {
				rbOuterCtx = txMgr.GetContext()
				return nil
			})).To(Succeed())
			Expect(txMgr.Rollback()).To(Succeed())
			sqlTx.onRollback = nil
			Expect(txMgr.GetContext()).To(Equal(outerCtx))
			txMgr.End()
			Expect(rbOuterCtx).To(Equal(outerCtx))
			Expect(txMgr.GetContext()).To(Equal(outerCtx))

			// 2. Unset context stays unset (context.Background()) across hooks even if hook #1 calls SetContext without ClearContext
			txMgr.ClearContext()
			var rbHook1Ctx context.Context
			Expect(txMgr.Start()).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				rbHook1Ctx = txMgr.GetContext()
				return nil
			})).To(Succeed())
			Expect(txMgr.AfterRollback(func() Error {
				txMgr.SetContext(innerCtx)
				return nil
			})).To(Succeed())
			Expect(txMgr.Rollback()).To(Succeed())
			txMgr.End()
			Expect(rbHook1Ctx).To(Equal(context.Background()))
			Expect(txMgr.GetContext()).To(Equal(context.Background()))
		})
	})
})
