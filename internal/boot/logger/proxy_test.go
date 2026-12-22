package logger_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/logger"
)

type spyHandler struct {
	inner     slog.Handler
	mu        *sync.Mutex
	records   *[]string
	tag       string
	withAttrs []slog.Attr
	groups    []string
}

func newSpyHandler(inner slog.Handler, tag string, records *[]string, mu *sync.Mutex) *spyHandler {
	return &spyHandler{
		inner:   inner,
		tag:     tag,
		records: records,
		mu:      mu,
	}
}

func (this *spyHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return this.inner.Enabled(ctx, level)
}

//nolint:gocritic,wrapcheck // Have to respect slog.Handler interface
func (this *spyHandler) Handle(ctx context.Context, r slog.Record) error {
	this.mu.Lock()
	*this.records = append(*this.records, this.tag+":"+r.Message)
	this.mu.Unlock()
	return this.inner.Handle(ctx, r)
}

func (this *spyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &spyHandler{
		inner:     this.inner.WithAttrs(attrs),
		mu:        this.mu,
		records:   this.records,
		tag:       this.tag,
		withAttrs: append(append([]slog.Attr(nil), this.withAttrs...), attrs...),
		groups:    this.groups,
	}
}

func (this *spyHandler) WithGroup(name string) slog.Handler {
	return &spyHandler{
		inner:     this.inner.WithGroup(name),
		mu:        this.mu,
		records:   this.records,
		tag:       this.tag,
		withAttrs: this.withAttrs,
		groups:    append(append([]string(nil), this.groups...), name),
	}
}

var _ = Describe("Logger WrapHandler proxy", func() {
	It("wraps the root logger and already-cloned loggers dynamically in registration order", func() {
		var buf bytes.Buffer
		lg := logger.NewLogger()
		lg.SetOutput(&buf)
		lg.SetColor(false)

		cloned := lg.Clone()
		withAttr := cloned.With("component", "auth")
		withGroup := withAttr.WithGroup("req")

		// No-op nil wrapper, empty With, empty WithGroup
		lg.WrapHandler(nil)
		Expect(withAttr.With().Handler()).NotTo(BeNil())
		Expect(withAttr.WithGroup("").Handler()).NotTo(BeNil())

		var mu sync.Mutex
		var seen []string

		lg.WrapHandler(func(next slog.Handler) slog.Handler {
			return newSpyHandler(next, "first", &seen, &mu)
		})
		lg.WrapHandler(func(next slog.Handler) slog.Handler {
			return newSpyHandler(next, "second", &seen, &mu)
		})

		lg.Info("root-msg")
		cloned.Info("cloned-msg")
		withGroup.Info("grouped-msg", "k", "v")

		Expect(seen).To(Equal([]string{
			"second:root-msg", "first:root-msg",
			"second:cloned-msg", "first:cloned-msg",
			"second:grouped-msg", "first:grouped-msg",
		}))
		out := buf.String()
		Expect(out).To(ContainSubstring("root-msg"))
		Expect(out).To(ContainSubstring("cloned-msg"))
		Expect(out).To(ContainSubstring("grouped-msg"))
		Expect(out).To(ContainSubstring("component=auth"))
		Expect(out).To(ContainSubstring("req.k=v"))

		// Reset clears wrappers
		lg.Reset()
		seen = nil
		lg.Info("after-reset")
		Expect(seen).To(BeEmpty())
	})

	It("handles concurrent resolve calls safely and nil/non-proxy handlers gracefully", func() {
		var zero logger.Logger
		zero.WrapHandler(func(next slog.Handler) slog.Handler { return next })
		Expect(zero.Handler()).To(BeNil())
		Expect(zero.GetFormat()).To(BeEmpty())
		zero.Reset()

		nonProxy := logger.Logger{Logger: slog.New(slog.DiscardHandler)}
		Expect(nonProxy.Handler()).NotTo(BeNil())
		Expect(nonProxy.GetFormat()).To(BeEmpty())
		nonProxy.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			return slog.NewTextHandler(w, opts)
		})
		// Force non-proxy Logger.Logger again, then Clone() so shared == nil in newProxyHandler
		nonProxy.Logger = slog.New(slog.DiscardHandler)
		nonProxy.SetOutput(&bytes.Buffer{})
		nonProxy.Logger = slog.New(slog.DiscardHandler)
		clonedFromNonProxy := nonProxy.Clone()
		clonedFromNonProxy.WrapHandler(func(next slog.Handler) slog.Handler { return next })
		clonedFromNonProxy.Info("from-non-proxy-clone")
		trackedFromNonProxy := nonProxy.NewTrackedChild()
		trackedFromNonProxy.Info("from-non-proxy-tracked")

		lg := logger.NewLogger()
		lg.SetOutput(&bytes.Buffer{})
		lg.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			return slog.NewTextHandler(w, opts)
		})
		lg.WrapHandler(func(next slog.Handler) slog.Handler {
			return next
		})

		// Directly exercise empty WithAttrs and WithGroup on proxyHandler
		rawProxy := lg.Logger.Handler()
		Expect(rawProxy.WithAttrs(nil)).To(Equal(rawProxy))
		Expect(rawProxy.WithGroup("")).To(Equal(rawProxy))

		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range 16 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				lg.Info("concurrent", "i", idx)
			}(i)
		}
		close(start)
		wg.Wait()
	})

	It("resolves LogValuer attributes (including inside groups) once at WithAttrs time", func() {
		var buf bytes.Buffer
		lg := logger.NewLogger()
		lg.SetOutput(&buf)
		lg.SetColor(false)

		calls := 0
		valuer := countingValuer{calls: &calls}

		child := lg.With(
			"top", valuer,
			slog.Group("nested", slog.Any("inner", valuer)),
		)
		Expect(calls).To(Equal(2))

		// Registering a new wrapper replays ops without re-evaluating LogValuer
		lg.WrapHandler(func(next slog.Handler) slog.Handler {
			return next
		})

		child.Info("valuer-msg")
		Expect(calls).To(Equal(2))
		out := buf.String()
		Expect(out).To(ContainSubstring("top=resolved-1"))
		Expect(out).To(ContainSubstring("nested.inner=resolved-2"))
	})

	It("keeps captured and derived slog.Handler live across in-place reconfigurations", func() {
		var buf1, buf2 bytes.Buffer
		lg := logger.NewLogger()
		lg.SetOutput(&buf1)
		lg.SetColor(false)

		captured := lg.Handler()
		derived := captured.WithAttrs([]slog.Attr{slog.String("pkg", "gorm")}).WithGroup("sql")
		derivedLogger := slog.New(derived)

		// SetOutput updates captured and derived handlers in place
		lg.SetOutput(&buf2)
		derivedLogger.Info("after-output", "op", "select")
		Expect(buf1.String()).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("after-output"))
		Expect(buf2.String()).To(ContainSubstring("pkg=gorm"))
		Expect(buf2.String()).To(ContainSubstring("sql.op=select"))

		// SetLogLevel filters on captured/derived handlers in place
		buf2.Reset()
		lg.SetLogLevel(slog.LevelWarn)
		Expect(derived.Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(derived.Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
		derivedLogger.Info("filtered-info")
		derivedLogger.Warn("allowed-warn")
		Expect(buf2.String()).NotTo(ContainSubstring("filtered-info"))
		Expect(buf2.String()).To(ContainSubstring("allowed-warn"))

		// SetFormat bumps base version so derived handlers rebuild with the new format
		buf2.Reset()
		lg.SetFormat("%level(%v)|%msg(%v)")
		derivedLogger.Warn("formatted-msg")
		Expect(buf2.String()).To(Equal("WARN|formatted-msg\n"))

		// SetColor and EnableColor bump base version on derived handlers
		buf2.Reset()
		lg.SetFormat("%clr(%level(%v)) %msg(%v)")
		lg.SetColor(true)
		derivedLogger.Warn("colored-msg")
		Expect(buf2.String()).To(ContainSubstring("\x1b["))
		buf2.Reset()
		lg.EnableColor()
		derivedLogger.Warn("auto-color-msg")
		Expect(buf2.String()).NotTo(ContainSubstring("\x1b["))

		// SetHandler swaps handler factory in place
		buf2.Reset()
		lg.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			return slog.NewJSONHandler(w, opts)
		})
		derivedLogger.Warn("json-msg", "rows", 3)
		Expect(buf2.String()).To(ContainSubstring(`"msg":"json-msg"`))
		Expect(buf2.String()).To(ContainSubstring(`"pkg":"gorm"`))

		// AddSource updates handler options in place
		buf2.Reset()
		lg.SetHandlerOptions(&slog.HandlerOptions{Level: slog.LevelWarn, AddSource: false})
		lg.AddSource()
		derivedLogger.Warn("with-source")
		Expect(buf2.String()).To(ContainSubstring(`"source":`))

		// WrapHandler and Reset apply to captured/derived handlers in place
		var mu sync.Mutex
		var seen []string
		lg.WrapHandler(func(next slog.Handler) slog.Handler {
			return newSpyHandler(next, "wrap", &seen, &mu)
		})
		derivedLogger.Warn("wrapped-msg")
		Expect(seen).To(Equal([]string{"wrap:wrapped-msg"}))

		buf2.Reset()
		seen = nil
		lg.Reset()
		derivedLogger.Warn("after-reset")
		Expect(seen).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("after-reset"))
		Expect(buf2.String()).NotTo(ContainSubstring(`"msg":`))
	})

	It("propagates SetOutput and non-overridden SetLogLevel to CloneTracked children and supports SyncFrom", func() {
		var buf1, buf2 bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&buf1)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelError)

		tracked := root.CloneTracked()
		trackedHandler := tracked.Handler()

		// Root SetOutput and SetLogLevel propagate to non-overridden tracked child
		root.SetOutput(&buf2)
		root.SetLogLevel(slog.LevelDebug)
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
		slog.New(trackedHandler).Debug("propagated-debug")
		Expect(buf1.String()).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("propagated-debug"))

		// Child-specific SetLogLevel marks level as overridden so root SetLogLevel does not overwrite it
		tracked.SetLogLevel(slog.LevelWarn)
		root.SetLogLevel(slog.LevelInfo)
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())

		// SyncFrom with override copies root handler/output and locks child level
		buf2.Reset()
		root.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			return slog.NewJSONHandler(w, opts)
		})
		override := slog.LevelError
		tracked.SyncFrom(root, &override)
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelError)).To(BeTrue())
		slog.New(trackedHandler).Error("synced-override")
		Expect(buf2.String()).To(ContainSubstring(`"msg":"synced-override"`))

		// SyncFrom with nil override clears override and restores root level propagation
		tracked.SyncFrom(root, nil)
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelInfo)).To(BeTrue())
		root.SetLogLevel(slog.LevelDebug)
		Expect(trackedHandler.Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())

		// Untrack stops future root propagation to the detached child
		var buf3 bytes.Buffer
		buf2.Reset()
		root.Untrack(tracked)
		root.SetOutput(&buf3)
		slog.New(trackedHandler).Debug("after-untrack")
		Expect(buf3.String()).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("after-untrack"))
	})

	It("is race-free under concurrent logging and reconfiguration", func() {
		buf := &syncBuffer{}
		root := logger.NewLogger()
		root.SetOutput(buf)
		root.SetColor(false)

		child := root.CloneTracked()
		captured := slog.New(child.Handler().WithAttrs([]slog.Attr{slog.String("k", "v")}))

		start := make(chan struct{})
		var wg sync.WaitGroup

		for i := range 8 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				for j := range 25 {
					captured.Info("msg", "worker", idx, "iter", j)
					child.With("w", idx).Debug("with-msg")
					_ = child.GetFormat()
					_ = child.IsColor()
					_ = child.GetHandlerOptions()
				}
			}(i)
		}

		wg.Go(func() {
			<-start
			for j := range 15 {
				root.SetOutput(buf)
				if j%2 == 0 {
					root.SetLogLevel(slog.LevelDebug)
					root.SetFormat("%level(%v) %msg(%v)")
					lvl := slog.LevelInfo
					child.SyncFrom(root, &lvl)
				} else {
					root.SetLogLevel(slog.LevelInfo)
					root.SetColor(false)
					child.SyncFrom(root, nil)
				}
				root.WrapHandler(func(next slog.Handler) slog.Handler { return next })
				time.Sleep(time.Millisecond)
			}
		})

		close(start)
		wg.Wait()
	})

	It("allows LogValuer in Logger.With to read logger configuration without deadlocking", func() {
		var buf bytes.Buffer
		lg := logger.NewLogger()
		lg.SetOutput(&buf)
		lg.SetColor(false)
		lg.SetFormat("%level(%v) %msg(%v)%attr( %k=%v)")

		calls := 0
		derived := lg.With("meta", reentrantValuer{lg: lg, calls: &calls})
		Expect(calls).To(Equal(1))

		derived.Info("hello")
		Expect(calls).To(Equal(1))
		Expect(buf.String()).To(ContainSubstring("meta=%level(%v) %msg(%v)%attr( %k=%v)"))
	})

	It("isolates SetHandlerOptions on With/WithGroup derivatives while keeping reads live before detach", func() {
		var buf1, buf2, buf3 bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&buf1)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelInfo)

		derived := root.With("req", "r1")
		nested := derived.WithGroup("sub")
		sibling := root.With("req", "r2")

		// Before detaching, derived reads live config from owner and stays live on parent updates
		root.SetOutput(&buf2)
		root.SetFormat("%level(%v) %msg(%v)%attr( %k=%v)")
		root.SetColor(true)
		Expect(derived.GetFormat()).To(Equal("%level(%v) %msg(%v)%attr( %k=%v)"))
		Expect(derived.IsColor()).To(BeTrue())
		Expect(derived.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))

		root.SetColor(false)
		clonedFromDerived := derived.Clone()
		Expect(clonedFromDerived.GetFormat()).To(Equal("%level(%v) %msg(%v)%attr( %k=%v)"))

		// Mutating derived detaches its own baseHolder without mutating root, sibling, or nested
		derived.SetHandlerOptions(&slog.HandlerOptions{Level: slog.LevelError})
		Expect(derived.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelError))
		Expect(root.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))
		Expect(sibling.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))

		derived.Warn("dropped-derived-warn")
		derived.Error("kept-derived-err")
		root.Info("root-still-info")
		sibling.Info("sibling-still-info")
		nested.Info("nested-still-info", "k", "v")

		Expect(buf1.String()).To(BeEmpty())
		out2 := buf2.String()
		Expect(out2).NotTo(ContainSubstring("dropped-derived-warn"))
		Expect(out2).To(ContainSubstring("kept-derived-err"))
		Expect(out2).To(ContainSubstring("req=r1"))
		Expect(out2).To(ContainSubstring("root-still-info"))
		Expect(out2).To(ContainSubstring("sibling-still-info"))
		Expect(out2).To(ContainSubstring("nested-still-info"))

		// Subsequent root output redirection updates root and sibling, but not the detached derivative
		buf2.Reset()
		root.SetOutput(&buf3)
		root.Info("root-on-buf3")
		sibling.Info("sibling-on-buf3")
		derived.Error("derived-still-on-buf2")
		Expect(buf3.String()).To(ContainSubstring("root-on-buf3"))
		Expect(buf3.String()).To(ContainSubstring("sibling-on-buf3"))
		Expect(buf3.String()).NotTo(ContainSubstring("derived-still-on-buf2"))
		Expect(buf2.String()).To(ContainSubstring("derived-still-on-buf2"))
	})

	It("isolates empty With() and WithGroup(\"\") derivatives with distinct proxies", func() {
		var buf1, buf2 bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&buf1)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelInfo)

		emptyWith := root.With()
		emptyGroup := root.WithGroup("")
		chainedEmpty := root.With("k", "v").With()

		// Live parent updates propagate to empty derivatives before detachment
		root.SetOutput(&buf2)
		Expect(emptyWith.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))
		Expect(emptyGroup.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))

		// Detaching empty derivatives must not mutate root's proxy base
		emptyWith.SetHandlerOptions(&slog.HandlerOptions{Level: slog.LevelError})
		emptyGroup.SetHandlerOptions(&slog.HandlerOptions{Level: slog.LevelWarn})
		chainedEmpty.SetHandlerOptions(&slog.HandlerOptions{Level: slog.LevelError})

		Expect(root.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))
		Expect(root.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeTrue())
		Expect(emptyWith.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
		Expect(emptyWith.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())
		Expect(emptyGroup.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(emptyGroup.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())

		buf2.Reset()
		root.Info("root-info")
		emptyWith.Warn("empty-with-dropped")
		emptyWith.Error("empty-with-err")
		emptyGroup.Info("empty-group-dropped")
		emptyGroup.Warn("empty-group-warn")
		chainedEmpty.Error("chained-empty-err")

		out := buf2.String()
		Expect(out).To(ContainSubstring("root-info"))
		Expect(out).NotTo(ContainSubstring("empty-with-dropped"))
		Expect(out).To(ContainSubstring("empty-with-err"))
		Expect(out).NotTo(ContainSubstring("empty-group-dropped"))
		Expect(out).To(ContainSubstring("empty-group-warn"))
		Expect(out).To(ContainSubstring("chained-empty-err"))
		Expect(out).To(ContainSubstring("k=v"))
	})

	It("invokes handler factories outside Logger.mu and discards stale out-of-order updates", func() {
		var buf1, buf2, buf3 bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&buf1)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelInfo)

		child := root.CloneTracked()

		// 1. Out-of-order SetOutput: goroutine 1 blocks in factory while goroutine 2 completes buf2
		blockFirst := make(chan struct{})
		releaseFirst := make(chan struct{})
		var armFirst atomic.Bool

		root.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			// Verify factory can read logger state without deadlocking on Logger.mu
			_ = root.GetHandlerOptions()
			if armFirst.CompareAndSwap(true, false) {
				close(blockFirst)
				<-releaseFirst
			}
			return slog.NewTextHandler(w, opts)
		})
		armFirst.Store(true)

		done1 := make(chan struct{})
		go func() {
			defer close(done1)
			root.SetOutput(&buf1)
		}()

		<-blockFirst
		root.SetOutput(&buf2)
		close(releaseFirst)
		<-done1

		// Both root and child must remain on buf2, never overwritten by stale buf1
		buf1.Reset()
		buf2.Reset()
		root.Info("root-latest")
		child.Info("child-latest")
		Expect(buf1.String()).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("root-latest"))
		Expect(buf2.String()).To(ContainSubstring("child-latest"))

		// 2. Out-of-order SetLogLevel: goroutine 1 blocks in factory while goroutine 2 sets LevelDebug
		blockLvl := make(chan struct{})
		releaseLvl := make(chan struct{})
		var armLvl atomic.Bool
		root.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			if armLvl.CompareAndSwap(true, false) {
				close(blockLvl)
				<-releaseLvl
			}
			return slog.NewTextHandler(w, opts)
		})
		armLvl.Store(true)

		doneLvl := make(chan struct{})
		go func() {
			defer close(doneLvl)
			root.SetLogLevel(slog.LevelError)
		}()

		<-blockLvl
		root.SetLogLevel(slog.LevelDebug)
		close(releaseLvl)
		<-doneLvl

		Expect(root.Handler().Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
		Expect(child.Handler().Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())

		// 3. CloneTracked catches up when parent mutates while child handler factory is running
		blockClone := make(chan struct{})
		releaseClone := make(chan struct{})
		var armClone atomic.Bool
		root.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			if armClone.CompareAndSwap(true, false) {
				close(blockClone)
				<-releaseClone
			}
			return slog.NewTextHandler(w, opts)
		})
		armClone.Store(true)

		var caughtUpChild *logger.Logger
		doneClone := make(chan struct{})
		go func() {
			defer close(doneClone)
			caughtUpChild = root.CloneTracked()
		}()

		<-blockClone
		root.SetOutput(&buf3)
		close(releaseClone)
		<-doneClone

		buf2.Reset()
		buf3.Reset()
		caughtUpChild.Info("caught-up")
		Expect(buf2.String()).To(BeEmpty())
		Expect(buf3.String()).To(ContainSubstring("caught-up"))

		// 4. SyncFrom preserves newer child output/level and rejects stale full-sync snapshots
		root.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			return slog.NewTextHandler(w, opts)
		})
		root.SetOutput(&buf1)
		root.SetLogLevel(slog.LevelInfo)
		child.SyncFrom(root, nil)

		staleSnap := logger.SnapshotConfig(root)

		// Newer SetOutput and SetLogLevel reach child before staleSnap is applied
		root.SetOutput(&buf2)
		root.SetLogLevel(slog.LevelDebug)
		logger.ApplySyncedConfig(child, staleSnap, nil, 0)

		buf1.Reset()
		buf2.Reset()
		Expect(child.Handler().Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
		child.Debug("kept-newer-output-and-level")
		Expect(buf1.String()).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("kept-newer-output-and-level"))

		// Stale SyncFrom snapshot older than child's lastSyncGen is ignored completely
		child.SyncFrom(root, nil)
		logger.ApplySyncedConfig(child, staleSnap, nil, 0)
		Expect(child.Handler().Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())

		// 5. SyncFromAtEpoch rejects stale Boot-era overrides after a newer Reset epoch
		warnLvl := slog.LevelWarn
		child.SyncFromAtEpoch(root, &warnLvl, 1)
		Expect(child.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(child.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())

		root.SetLogLevel(slog.LevelError)
		child.SyncFromAtEpoch(root, nil, 2)
		Expect(child.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
		Expect(child.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())

		// Even with post-Reset root snapshot, stale epoch=1 WARN override is rejected
		postResetSnap := logger.SnapshotConfig(root)
		logger.ApplySyncedConfig(child, postResetSnap, &warnLvl, 1)
		Expect(child.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
		Expect(child.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())
	})

	It("isolates derived.Reset() wrappers, resolves owner in CloneTracked/NewTrackedChild, and propagates to grandchildren", func() {
		var buf1, buf2 bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&buf1)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelInfo)

		var mu sync.Mutex
		var seen []string
		root.WrapHandler(func(next slog.Handler) slog.Handler {
			return newSpyHandler(next, "rootwrap", &seen, &mu)
		})

		derived := root.With("k", "v")
		sibling := root.With("s", "1")

		// Resetting a derived logger clears only its own wrapper chain, not root or siblings
		derived.Reset()
		derived.Info("from-derived")
		root.Info("from-root")
		sibling.Info("from-sibling")
		Expect(seen).To(Equal([]string{"rootwrap:from-root", "rootwrap:from-sibling"}))

		// CloneTracked and NewTrackedChild on a derivative resolve owner and register on root
		attachedDerived := root.With("tag", "t1")
		trackedFromDerived := attachedDerived.CloneTracked()
		shallowFromDerived := attachedDerived.NewTrackedChild()
		grandchild := trackedFromDerived.CloneTracked()

		root.SetOutput(&buf2)
		root.SetLogLevel(slog.LevelDebug)

		buf1.Reset()
		buf2.Reset()
		trackedFromDerived.Debug("tracked-from-derived")
		shallowFromDerived.Debug("shallow-from-derived")
		grandchild.Debug("grandchild-msg")

		Expect(buf1.String()).To(BeEmpty())
		Expect(buf2.String()).To(ContainSubstring("tracked-from-derived"))
		Expect(buf2.String()).To(ContainSubstring("shallow-from-derived"))
		Expect(buf2.String()).To(ContainSubstring("grandchild-msg"))
	})

	It("keeps With owner and proxy base consistent when a LogValuer detaches the source derivative", func() {
		var buf bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&buf)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelInfo)

		derived := root.With("a", "1")
		child := derived.With("b", detachingValuer{target: derived})

		// derived detached to ERROR during LogValuer, while child captured root's proxy+owner atomically
		Expect(derived.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelError))
		Expect(derived.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(child.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelInfo))
		Expect(child.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeTrue())

		child.Info("child-consistent")
		Expect(buf.String()).To(ContainSubstring("child-consistent"))
		Expect(buf.String()).To(ContainSubstring("a=1"))
		Expect(buf.String()).To(ContainSubstring("b=detached"))
	})

	It("serializes concurrent writes across handler rebuilds on the same unsynchronized io.Writer", func() {
		var plainBuf bytes.Buffer
		root := logger.NewLogger()
		root.SetOutput(&plainBuf)
		root.SetColor(false)
		root.SetLogLevel(slog.LevelInfo)

		child := root.CloneTracked()
		start := make(chan struct{})
		var wg sync.WaitGroup

		for i := range 4 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				for j := range 20 {
					root.Info("root-write", "w", idx, "i", j)
					child.Info("child-write", "w", idx, "i", j)
				}
			}(i)
		}

		wg.Go(func() {
			<-start
			for j := range 15 {
				root.SetOutput(&plainBuf)
				if j%2 == 0 {
					root.SetFormat("%level(%v) %msg(%v)")
				} else {
					root.SetFormat(logger.DefaultFormat)
				}
			}
		})

		close(start)
		wg.Wait()
	})

	It("handles SetOutput with structs wrapping non-comparable writers without panicking", func() {
		var buf bytes.Buffer
		lg := logger.NewLogger()
		lg.SetColor(false)

		wrapped := struct{ io.Writer }{Writer: writerFunc(buf.Write)}
		lg.SetOutput(wrapped)
		lg.SetOutput(wrapped)

		lg.Info("non-comparable-writer")
		Expect(buf.String()).To(ContainSubstring("non-comparable-writer"))
	})
})

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) {
	return f(p)
}

type detachingValuer struct {
	target *logger.Logger
}

func (this detachingValuer) LogValue() slog.Value {
	this.target.SetHandlerOptions(&slog.HandlerOptions{Level: slog.LevelError})
	return slog.StringValue("detached")
}

type reentrantValuer struct {
	lg    *logger.Logger
	calls *int
}

func (this reentrantValuer) LogValue() slog.Value {
	*this.calls++
	_ = this.lg.GetHandlerOptions()
	_ = this.lg.IsColor()
	return slog.StringValue(this.lg.GetFormat())
}

type syncBuffer struct {
	buf bytes.Buffer
	mu  sync.Mutex
}

func (this *syncBuffer) Write(p []byte) (int, error) {
	this.mu.Lock()
	defer this.mu.Unlock()
	//nolint:wrapcheck // Test io.Writer helper
	return this.buf.Write(p)
}

type countingValuer struct {
	calls *int
}

func (this countingValuer) LogValue() slog.Value {
	*this.calls++
	return slog.StringValue("resolved-" + strconv.Itoa(*this.calls))
}
