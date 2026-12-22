package logger_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strconv"
	"sync"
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
})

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
