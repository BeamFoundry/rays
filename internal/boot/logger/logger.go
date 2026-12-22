// Package logger provides structured logging facilities with custom log levels,
// pattern layouts, ANSI color support, and slog integration for Rays.
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"time"
)

type syncWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (this *syncWriter) Write(p []byte) (int, error) {
	this.mu.Lock()
	defer this.mu.Unlock()
	//nolint:wrapcheck // Preserve underlying io.Writer error directly
	return this.w.Write(p)
}

func wrapOutput(prev, next io.Writer) io.Writer {
	if sw, ok := prev.(*syncWriter); ok {
		prevVal, nextVal := reflect.ValueOf(sw.w), reflect.ValueOf(next)
		if prevVal.IsValid() && nextVal.IsValid() && prevVal.Type() == nextVal.Type() &&
			prevVal.Comparable() && nextVal.Comparable() && sw.w == next {
			return sw
		}
	}
	return &syncWriter{w: next, mu: &sync.Mutex{}}
}

type loggerConfig struct {
	output      io.Writer
	options     *slog.HandlerOptions
	handlerFunc func(io.Writer, *slog.HandlerOptions) slog.Handler
	color       *bool
	format      string
	configGen   uint64
	outputGen   uint64
	levelGen    uint64
	formatSet   bool
}

// Logger wraps slog.Logger with support for custom log levels (Trace, Fatal),
// dynamic format patterns, ANSI color modes, and handler configuration.
type Logger struct {
	*slog.Logger
	output           io.Writer
	mu               *sync.Mutex
	owner            *Logger
	options          *slog.HandlerOptions
	handlerFunc      func(io.Writer, *slog.HandlerOptions) slog.Handler
	color            *bool
	format           string
	tracked          []*Logger
	configGen        uint64
	outputGen        uint64
	levelGen         uint64
	lastOutputGen    uint64
	lastLevelGen     uint64
	lastSyncGen      uint64
	lastRoutingEpoch uint64
	formatSet        bool
	levelOverridden  bool
	derived          bool
}

// NewLogger initializes and returns a new Logger writing to os.Stderr with default settings.
func NewLogger() *Logger {
	return Logger{}.New()
}

// New initializes and returns a new Logger writing to os.Stderr with default settings.
//
//nolint:gocritic // Value receiver preserves Logger{}.New() construction idiom
func (this Logger) New() *Logger {
	this.mu = &sync.Mutex{}
	this.output = wrapOutput(nil, os.Stderr)
	this.handlerFunc = defaultHandlerfunc
	this.options = defaultHandlerOptions()
	this.configGen = 1
	handler := this.handlerFunc(this.output, this.cloneOptions())
	this.Logger = slog.New(newProxyHandler(newBaseHolder(handler, this.configGen), &wrapperChain{}))
	return &this
}

func (this *Logger) lock() {
	if this.mu != nil {
		this.mu.Lock()
	}
}

func (this *Logger) unlock() {
	if this.mu != nil {
		this.mu.Unlock()
	}
}

func (this *Logger) currentOwner() *Logger {
	this.lock()
	owner := this.owner
	this.unlock()
	return owner
}

func (this *Logger) resolveOwner() *Logger {
	if owner := this.currentOwner(); owner != nil {
		return owner
	}
	return this
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

func (this *Logger) proxyHandler() *proxyHandler {
	if this.Logger == nil {
		return nil
	}
	if p, ok := this.Logger.Handler().(*proxyHandler); ok {
		return p
	}
	return nil
}

// Handler returns the live slog.Handler proxy for this Logger.
// To decorate the active handler, use WrapHandler rather than wrapping a
// captured Handler() inside SetHandler.
func (this *Logger) Handler() slog.Handler {
	if this.Logger == nil {
		return nil
	}
	return this.Logger.Handler()
}

func buildHandler(cfg *loggerConfig) slog.Handler {
	handler := cfg.handlerFunc(cfg.output, cfg.options)
	if cfg.formatSet {
		if h, ok := handler.(interface{ SetFormat(string) }); ok {
			h.SetFormat(cfg.format)
		}
	}
	if cfg.color != nil {
		if h, ok := handler.(interface{ SetColor(bool) }); ok {
			h.SetColor(*cfg.color)
		}
	} else {
		switch h := handler.(type) {
		case interface{ EnableColor() }:
			h.EnableColor()
		case interface{ SetColor(bool) }:
			h.SetColor(isTerminal(cfg.output))
		default:
		}
	}
	return handler
}

func (this *Logger) publishConfig(cfg *loggerConfig) {
	handler := buildHandler(cfg)
	if p := this.proxyHandler(); p != nil {
		p.base.Load().setOrdered(handler, cfg.configGen)
		return
	}
	this.lock()
	this.Logger = slog.New(newProxyHandler(newBaseHolder(handler, cfg.configGen), &wrapperChain{}))
	this.unlock()
}

func (this *Logger) snapshotConfigLocked() *loggerConfig {
	return &loggerConfig{
		output:      this.output,
		handlerFunc: this.handlerFunc,
		options:     this.cloneOptions(),
		color:       cloneBoolPtr(this.color),
		format:      this.format,
		formatSet:   this.formatSet,
		configGen:   this.configGen,
		outputGen:   this.outputGen,
		levelGen:    this.levelGen,
	}
}

func (this *Logger) snapshotConfig() *loggerConfig {
	this.lock()
	defer this.unlock()
	return this.snapshotConfigLocked()
}

func (this *Logger) snapshotForClone() (*loggerConfig, *wrapperChain) {
	this.lock()
	defer this.unlock()
	var shared *wrapperChain
	if p := this.proxyHandler(); p != nil {
		shared = p.shared.Load()
	}
	return this.snapshotConfigLocked(), shared
}

func (this *Logger) prepareMutate(mutate func()) (*loggerConfig, []*Logger) {
	var ownerCfg *loggerConfig
	if owner := this.currentOwner(); owner != nil {
		ownerCfg = owner.snapshotConfig()
	}

	this.lock()
	if this.owner != nil {
		this.output = ownerCfg.output
		this.handlerFunc = ownerCfg.handlerFunc
		this.options = ownerCfg.options
		this.color = ownerCfg.color
		this.format = ownerCfg.format
		this.formatSet = ownerCfg.formatSet
		this.owner = nil
		if p := this.proxyHandler(); p != nil {
			p.base.Store(newBaseHolder(p.base.Load().snapshot().handler, 0))
		}
	}
	mutate()
	this.configGen++
	cfg := this.snapshotConfigLocked()
	tracked := slices.Clone(this.tracked)
	this.unlock()
	return cfg, tracked
}

// WrapHandler registers a wrapper function to decorate the underlying slog.Handler
// for this Logger and all of its cloned instances.
func (this *Logger) WrapHandler(wrapper func(slog.Handler) slog.Handler) {
	if wrapper == nil {
		return
	}
	if p := this.proxyHandler(); p != nil {
		p.shared.Load().add(wrapper)
	}
}

// Clone creates a duplicate copy of the Logger with independent configuration.
func (this *Logger) Clone() *Logger {
	src := this.resolveOwner()
	cfg, shared := src.snapshotForClone()
	handler := buildHandler(cfg)
	return &Logger{
		Logger:      slog.New(newProxyHandler(newBaseHolder(handler, 1), shared)),
		mu:          &sync.Mutex{},
		output:      cfg.output,
		handlerFunc: cfg.handlerFunc,
		options:     cfg.options,
		color:       cfg.color,
		format:      cfg.format,
		formatSet:   cfg.formatSet,
		configGen:   1,
	}
}

// CloneTracked creates a duplicate copy of the Logger that remains tracked by the
// parent for output and non-overridden log level propagation.
func (this *Logger) CloneTracked() *Logger {
	src := this.resolveOwner()
	cfg, shared := src.snapshotForClone()
	handler := buildHandler(cfg)
	child := &Logger{
		Logger:        slog.New(newProxyHandler(newBaseHolder(handler, 1), shared)),
		mu:            &sync.Mutex{},
		output:        cfg.output,
		handlerFunc:   cfg.handlerFunc,
		options:       cfg.options,
		color:         cfg.color,
		format:        cfg.format,
		formatSet:     cfg.formatSet,
		configGen:     1,
		lastOutputGen: cfg.outputGen,
		lastLevelGen:  cfg.levelGen,
		lastSyncGen:   cfg.configGen,
	}

	src.lock()
	src.tracked = append(src.tracked, child)
	stale := src.configGen != cfg.configGen
	src.unlock()

	if stale {
		child.SyncFrom(src, nil)
	}
	return child
}

// NewTrackedChild creates and registers a tracked child Logger borrowing this Logger's
// current effective base handler without invoking handlerFunc. Callers should synchronize
// the child via SyncFrom / SyncFromAtEpoch once registered.
func (this *Logger) NewTrackedChild() *Logger {
	src := this.resolveOwner()
	src.lock()
	p := src.proxyHandler()
	if p == nil {
		src.unlock()
		return src.CloneTracked()
	}
	cfg := src.snapshotConfigLocked()
	child := &Logger{
		Logger:        slog.New(newProxyHandler(newBaseHolder(p.base.Load().snapshot().handler, 0), p.shared.Load())),
		mu:            &sync.Mutex{},
		output:        cfg.output,
		handlerFunc:   cfg.handlerFunc,
		options:       cfg.options,
		color:         cfg.color,
		format:        cfg.format,
		formatSet:     cfg.formatSet,
		lastOutputGen: cfg.outputGen,
		lastLevelGen:  cfg.levelGen,
	}
	src.tracked = append(src.tracked, child)
	src.unlock()
	return child
}

// Untrack removes child from this Logger's tracked children list.
func (this *Logger) Untrack(child *Logger) {
	this.lock()
	defer this.unlock()
	this.tracked = slices.DeleteFunc(this.tracked, func(c *Logger) bool {
		return c == child
	})
}

// SyncFrom copies handler, output, format, color, and options from src and updates
// this Logger's underlying handler in place. When levelOverride is non-nil, it is used
// as this Logger's level and marks the level as overridden; otherwise src's level is used.
// Generation checks ensure stale snapshots cannot overwrite newer parent updates.
func (this *Logger) SyncFrom(src *Logger, levelOverride *slog.Level) {
	this.applySyncedConfig(src.snapshotConfig(), levelOverride, 0)
}

// SyncFromAtEpoch behaves like SyncFrom while additionally gating the sync against a
// monotonic lifecycle routingEpoch so stale overrides from an earlier Boot cannot undo a Reset.
func (this *Logger) SyncFromAtEpoch(src *Logger, levelOverride *slog.Level, routingEpoch uint64) {
	this.applySyncedConfig(src.snapshotConfig(), levelOverride, routingEpoch)
}

func (this *Logger) applySyncedConfig(cfg *loggerConfig, levelOverride *slog.Level, routingEpoch uint64) {
	this.lock()
	if routingEpoch > 0 && routingEpoch < this.lastRoutingEpoch {
		this.unlock()
		return
	}
	if routingEpoch <= this.lastRoutingEpoch && cfg.configGen < this.lastSyncGen {
		this.unlock()
		return
	}
	if routingEpoch > this.lastRoutingEpoch {
		this.lastRoutingEpoch = routingEpoch
	}
	this.lastSyncGen = cfg.configGen

	prevLevel := this.options.Level
	this.handlerFunc = cfg.handlerFunc
	this.options = cfg.options
	this.color = cfg.color
	this.format = cfg.format
	this.formatSet = cfg.formatSet

	if cfg.outputGen >= this.lastOutputGen {
		this.output = cfg.output
		this.lastOutputGen = cfg.outputGen
	}

	if levelOverride != nil {
		this.options.Level = *levelOverride
		this.levelOverridden = true
	} else {
		this.levelOverridden = false
		if cfg.levelGen < this.lastLevelGen {
			this.options.Level = prevLevel
		} else {
			this.lastLevelGen = cfg.levelGen
		}
	}

	this.configGen++
	childCfg := this.snapshotConfigLocked()
	this.unlock()

	this.publishConfig(childCfg)
}

// getFramePointer captures the program counter of the calling stack frame skipping the requested depth.
func (this *Logger) getFramePointer(skip int) uintptr {
	pc := make([]uintptr, 32)
	runtime.Callers(4+skip, pc)
	return pc[0]
}

// SetDefault sets this Logger as the standard library's default slog logger.
func (this *Logger) SetDefault() {
	this.lock()
	lg := this.Logger
	this.unlock()
	slog.SetDefault(lg)
}

// log constructs and handles a slog.Record at the given level with the caller's program counter.
func (this *Logger) log(ctx context.Context, level slog.Level, msg string, args ...any) {
	if this.Enabled(ctx, level) {
		record := slog.Record{
			Time:    time.Now(),
			Message: msg,
			Level:   level,
			PC:      this.getFramePointer(0),
		}
		record.Add(args...)
		//nolint:errcheck // Not tested
		this.Handler().Handle(ctx, record)
	}
}

// AddSource enables source file and line number reporting in log outputs.
func (this *Logger) AddSource() {
	cfg, _ := this.prepareMutate(func() {
		this.options.AddSource = true
	})
	this.publishConfig(cfg)
}

// SetHandler configures a new handler factory function and rebuilds the underlying slog.Logger.
func (this *Logger) SetHandler(handlerFunc func(io.Writer, *slog.HandlerOptions) slog.Handler) {
	cfg, _ := this.prepareMutate(func() {
		this.handlerFunc = handlerFunc
	})
	this.publishConfig(cfg)
}

// SetLogLevel sets the minimum logging level required to emit records.
func (this *Logger) SetLogLevel(level slog.Level) {
	cfg, tracked := this.prepareMutate(func() {
		this.options.Level = level
		this.levelOverridden = true
		this.levelGen++
	})
	this.publishConfig(cfg)

	for _, child := range tracked {
		child.syncLogLevelFromParent(level, cfg.levelGen)
	}
}

func (this *Logger) syncLogLevelFromParent(level slog.Level, levelGen uint64) {
	this.lock()
	if this.levelOverridden || levelGen < this.lastLevelGen {
		this.unlock()
		return
	}
	this.options.Level = level
	this.lastLevelGen = levelGen
	this.levelGen++
	this.configGen++
	cfg := this.snapshotConfigLocked()
	tracked := slices.Clone(this.tracked)
	this.unlock()

	this.publishConfig(cfg)

	for _, child := range tracked {
		child.syncLogLevelFromParent(level, cfg.levelGen)
	}
}

// SetOutput redirects logging output to the specified io.Writer.
func (this *Logger) SetOutput(output io.Writer) {
	cfg, tracked := this.prepareMutate(func() {
		this.output = wrapOutput(this.output, output)
		this.outputGen++
	})
	this.publishConfig(cfg)

	for _, child := range tracked {
		child.syncOutputFromParent(cfg.output, cfg.outputGen)
	}
}

func (this *Logger) syncOutputFromParent(output io.Writer, outputGen uint64) {
	this.lock()
	if outputGen < this.lastOutputGen {
		this.unlock()
		return
	}
	this.output = output
	this.lastOutputGen = outputGen
	this.outputGen++
	this.configGen++
	cfg := this.snapshotConfigLocked()
	tracked := slices.Clone(this.tracked)
	this.unlock()

	this.publishConfig(cfg)

	for _, child := range tracked {
		child.syncOutputFromParent(output, cfg.outputGen)
	}
}

func (this *Logger) rawHandler() slog.Handler {
	if p := this.proxyHandler(); p != nil {
		return p.base.Load().snapshot().handler
	}
	return nil
}

// SetFormat configures the pattern layout format on the underlying handler if supported.
func (this *Logger) SetFormat(format string) {
	cfg, _ := this.prepareMutate(func() {
		this.format = format
		this.formatSet = true
	})
	this.publishConfig(cfg)
}

// GetFormat returns the currently configured pattern layout format string.
func (this *Logger) GetFormat() string {
	if owner := this.currentOwner(); owner != nil {
		return owner.GetFormat()
	}
	this.lock()
	defer this.unlock()
	if h, ok := this.rawHandler().(interface{ GetFormat() string }); ok {
		return h.GetFormat()
	}
	return this.format
}

// SetColor explicitly forces ANSI color output on or off.
func (this *Logger) SetColor(enabled bool) {
	cfg, _ := this.prepareMutate(func() {
		this.color = &enabled
	})
	this.publishConfig(cfg)
}

// EnableColor sets ANSI color output to automatic detection based on terminal capability.
func (this *Logger) EnableColor() {
	cfg, _ := this.prepareMutate(func() {
		this.color = nil
	})
	this.publishConfig(cfg)
}

// IsColor reports whether ANSI color output is enabled.
func (this *Logger) IsColor() bool {
	if owner := this.currentOwner(); owner != nil {
		return owner.IsColor()
	}
	this.lock()
	defer this.unlock()
	if h, ok := this.rawHandler().(interface{ IsColor() bool }); ok {
		return h.IsColor()
	}
	if this.color != nil {
		return *this.color
	}
	return isTerminal(this.output)
}

// Reset restores the logger to its default handler, format, and color mode
// while preserving the logger's output and handler options, including the configured log level.
func (this *Logger) Reset() {
	cfg, _ := this.prepareMutate(func() {
		this.format = ""
		this.formatSet = false
		this.color = nil
		this.handlerFunc = defaultHandlerfunc
		if p := this.proxyHandler(); p != nil {
			if this.derived {
				p.shared.Store(&wrapperChain{})
			} else {
				p.shared.Load().clear()
			}
		}
	})
	this.publishConfig(cfg)
}

// Fatal logs a message at LevelFatal using context.Background().
func (this *Logger) Fatal(msg string, args ...any) {
	this.log(context.Background(), LevelFatal, msg, args...)
}

// FatalContext logs a message at LevelFatal with the provided context.
func (this *Logger) FatalContext(ctx context.Context, msg string, args ...any) {
	this.log(ctx, LevelFatal, msg, args...)
}

// Trace logs a message at LevelTrace using context.Background().
func (this *Logger) Trace(msg string, args ...any) {
	this.log(context.Background(), LevelTrace, msg, args...)
}

// TraceContext logs a message at LevelTrace with the provided context.
func (this *Logger) TraceContext(ctx context.Context, msg string, args ...any) {
	this.log(ctx, LevelTrace, msg, args...)
}

// Printf formats and logs an informational message at LevelInfo.
func (this *Logger) Printf(format string, v ...any) {
	this.log(context.Background(), LevelInfo, fmt.Sprintf(format, v...))
}

func (this *Logger) captureForDerive() (lg *slog.Logger, owner *Logger) {
	this.lock()
	lg = this.Logger
	owner = this.owner
	if owner == nil {
		owner = this
	}
	if p := this.proxyHandler(); p != nil {
		lg = slog.New(p.cloneProxy())
	}
	this.unlock()
	return lg, owner
}

// With returns a new Logger that includes the given attributes in each subsequent log output.
func (this *Logger) With(args ...any) *Logger {
	lg, owner := this.captureForDerive()
	return &Logger{
		Logger:  lg.With(args...),
		mu:      &sync.Mutex{},
		owner:   owner,
		derived: true,
	}
}

// WithGroup returns a new Logger that starts a group with the given name.
func (this *Logger) WithGroup(name string) *Logger {
	lg, owner := this.captureForDerive()
	return &Logger{
		Logger:  lg.WithGroup(name),
		mu:      &sync.Mutex{},
		owner:   owner,
		derived: true,
	}
}

// GetHandlerOptions returns a copy of the underlying slog.HandlerOptions.
func (this *Logger) GetHandlerOptions() slog.HandlerOptions {
	if owner := this.currentOwner(); owner != nil {
		return owner.GetHandlerOptions()
	}
	this.lock()
	defer this.unlock()
	if this.options == nil {
		return slog.HandlerOptions{}
	}
	return *this.options
}

// SetHandlerOptions replaces the logger's HandlerOptions and rebuilds the underlying handler.
func (this *Logger) SetHandlerOptions(options *slog.HandlerOptions) {
	if options == nil {
		options = &slog.HandlerOptions{}
	}
	cfg, _ := this.prepareMutate(func() {
		this.options = options
		this.levelOverridden = options.Level != nil
	})
	this.publishConfig(cfg)
}

// cloneOptions returns a copy of the logger's HandlerOptions.
func (this *Logger) cloneOptions() *slog.HandlerOptions {
	if this.options == nil {
		return nil
	}
	opts := *this.options
	return &opts
}
