// Package logger provides structured logging facilities with custom log levels,
// pattern layouts, ANSI color support, and slog integration for Rays.
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"
)

type loggerConfig struct {
	output      io.Writer
	options     *slog.HandlerOptions
	handlerFunc func(io.Writer, *slog.HandlerOptions) slog.Handler
	color       *bool
	format      string
	formatSet   bool
}

// Logger wraps slog.Logger with support for custom log levels (Trace, Fatal),
// dynamic format patterns, ANSI color modes, and handler configuration.
type Logger struct {
	*slog.Logger
	output          io.Writer
	mu              *sync.Mutex
	options         *slog.HandlerOptions
	handlerFunc     func(io.Writer, *slog.HandlerOptions) slog.Handler
	color           *bool
	format          string
	tracked         []*Logger
	formatSet       bool
	levelOverridden bool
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
	this.output = os.Stderr
	this.handlerFunc = defaultHandlerfunc
	this.options = defaultHandlerOptions()
	handler := this.handlerFunc(this.output, this.cloneOptions())
	this.setEffectiveHandlerLocked(handler)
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

// Handler returns the live slog.Handler for this Logger.
func (this *Logger) Handler() slog.Handler {
	if this.Logger == nil {
		return nil
	}
	return this.Logger.Handler()
}

func (this *Logger) setEffectiveHandlerLocked(handler slog.Handler) {
	if p := this.proxyHandler(); p != nil {
		p.base.set(handler)
		return
	}
	this.Logger = slog.New(newProxyHandler(newBaseHolder(handler), &wrapperChain{}))
}

func (this *Logger) rebuildHandlerLocked() {
	handler := this.handlerFunc(this.output, this.cloneOptions())
	handler = this.applyHandlerSettingsLocked(handler)
	this.setEffectiveHandlerLocked(handler)
}

// WrapHandler registers a wrapper function to decorate the underlying slog.Handler
// for this Logger and all of its cloned instances.
func (this *Logger) WrapHandler(wrapper func(slog.Handler) slog.Handler) {
	if wrapper == nil {
		return
	}
	if p := this.proxyHandler(); p != nil {
		p.shared.add(wrapper)
	}
}

func (this *Logger) cloneLocked() *Logger {
	var shared *wrapperChain
	if p := this.proxyHandler(); p != nil {
		shared = p.shared
	}
	child := &Logger{
		mu:          &sync.Mutex{},
		output:      this.output,
		handlerFunc: this.handlerFunc,
		options:     this.cloneOptions(),
		format:      this.format,
		formatSet:   this.formatSet,
		color:       cloneBoolPtr(this.color),
	}
	handler := child.handlerFunc(child.output, child.options)
	handler = child.applyHandlerSettingsLocked(handler)
	child.Logger = slog.New(newProxyHandler(newBaseHolder(handler), shared))
	return child
}

// Clone creates a duplicate copy of the Logger with independent configuration.
func (this *Logger) Clone() *Logger {
	this.lock()
	defer this.unlock()
	return this.cloneLocked()
}

// CloneTracked creates a duplicate copy of the Logger that remains tracked by the
// parent for output and non-overridden log level propagation.
func (this *Logger) CloneTracked() *Logger {
	this.lock()
	defer this.unlock()
	child := this.cloneLocked()
	this.tracked = append(this.tracked, child)
	return child
}

func (this *Logger) snapshotConfig() loggerConfig {
	this.lock()
	defer this.unlock()
	return loggerConfig{
		output:      this.output,
		handlerFunc: this.handlerFunc,
		options:     this.cloneOptions(),
		color:       cloneBoolPtr(this.color),
		format:      this.format,
		formatSet:   this.formatSet,
	}
}

// SyncFrom copies handler, output, format, color, and options from src and updates
// this Logger's underlying handler in place. When levelOverride is non-nil, it is used
// as this Logger's level and marks the level as overridden; otherwise src's level is used.
func (this *Logger) SyncFrom(src *Logger, levelOverride *slog.Level) {
	cfg := src.snapshotConfig()

	this.lock()
	defer this.unlock()
	this.output = cfg.output
	this.handlerFunc = cfg.handlerFunc
	this.options = cfg.options
	this.color = cfg.color
	this.format = cfg.format
	this.formatSet = cfg.formatSet
	if levelOverride != nil {
		this.options.Level = *levelOverride
		this.levelOverridden = true
	} else {
		this.levelOverridden = false
	}
	this.rebuildHandlerLocked()
}

// applyHandlerSettingsLocked applies format, level, and color configurations to the target handler.
func (this *Logger) applyHandlerSettingsLocked(handler slog.Handler) slog.Handler {
	if this.formatSet {
		if h, ok := handler.(interface{ SetFormat(string) }); ok {
			h.SetFormat(this.format)
		}
	}
	if this.color != nil {
		if h, ok := handler.(interface{ SetColor(bool) }); ok {
			h.SetColor(*this.color)
		}
	} else {
		switch h := handler.(type) {
		case interface{ EnableColor() }:
			h.EnableColor()
		case interface{ SetColor(bool) }:
			h.SetColor(isTerminal(this.output))
		default:
		}
	}
	return handler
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
	this.lock()
	defer this.unlock()
	this.options.AddSource = true
	this.rebuildHandlerLocked()
}

// SetHandler configures a new handler factory function and rebuilds the underlying slog.Logger.
func (this *Logger) SetHandler(handlerFunc func(io.Writer, *slog.HandlerOptions) slog.Handler) {
	this.lock()
	defer this.unlock()
	this.handlerFunc = handlerFunc
	this.rebuildHandlerLocked()
}

// SetLogLevel sets the minimum logging level required to emit records.
func (this *Logger) SetLogLevel(level slog.Level) {
	this.lock()
	this.options.Level = level
	this.levelOverridden = true
	this.rebuildHandlerLocked()
	tracked := slices.Clone(this.tracked)
	this.unlock()

	for _, child := range tracked {
		child.syncLogLevelFromParent(level)
	}
}

func (this *Logger) syncLogLevelFromParent(level slog.Level) {
	this.lock()
	defer this.unlock()
	if this.levelOverridden {
		return
	}
	this.options.Level = level
	this.rebuildHandlerLocked()
}

// SetOutput redirects logging output to the specified io.Writer.
func (this *Logger) SetOutput(output io.Writer) {
	this.lock()
	this.output = output
	this.rebuildHandlerLocked()
	tracked := slices.Clone(this.tracked)
	this.unlock()

	for _, child := range tracked {
		child.SetOutput(output)
	}
}

func (this *Logger) rawHandler() slog.Handler {
	if p := this.proxyHandler(); p != nil {
		return p.base.snapshot().handler
	}
	return nil
}

// SetFormat configures the pattern layout format on the underlying handler if supported.
func (this *Logger) SetFormat(format string) {
	this.lock()
	defer this.unlock()
	this.format = format
	this.formatSet = true
	if h, ok := this.rawHandler().(interface{ SetFormat(string) }); ok {
		h.SetFormat(format)
		this.proxyHandler().base.bump()
	}
}

// GetFormat returns the currently configured pattern layout format string.
func (this *Logger) GetFormat() string {
	this.lock()
	defer this.unlock()
	if h, ok := this.rawHandler().(interface{ GetFormat() string }); ok {
		return h.GetFormat()
	}
	return this.format
}

// SetColor explicitly forces ANSI color output on or off.
func (this *Logger) SetColor(enabled bool) {
	this.lock()
	defer this.unlock()
	this.color = &enabled
	if h, ok := this.rawHandler().(interface{ SetColor(bool) }); ok {
		h.SetColor(enabled)
		this.proxyHandler().base.bump()
	}
}

// EnableColor sets ANSI color output to automatic detection based on terminal capability.
func (this *Logger) EnableColor() {
	this.lock()
	defer this.unlock()
	this.color = nil
	switch h := this.rawHandler().(type) {
	case interface{ EnableColor() }:
		h.EnableColor()
		this.proxyHandler().base.bump()
	case interface{ SetColor(bool) }:
		h.SetColor(isTerminal(this.output))
		this.proxyHandler().base.bump()
	default:
	}
}

// IsColor reports whether ANSI color output is enabled.
func (this *Logger) IsColor() bool {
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
	this.lock()
	defer this.unlock()
	this.format = ""
	this.formatSet = false
	this.color = nil
	this.handlerFunc = defaultHandlerfunc
	if p := this.proxyHandler(); p != nil && p.shared != nil {
		p.shared.clear()
	}
	handler := this.handlerFunc(this.output, this.cloneOptions())
	this.setEffectiveHandlerLocked(handler)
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

// With returns a new Logger that includes the given attributes in each subsequent log output.
func (this *Logger) With(args ...any) *Logger {
	this.lock()
	defer this.unlock()
	return &Logger{
		Logger:      this.Logger.With(args...),
		mu:          &sync.Mutex{},
		output:      this.output,
		handlerFunc: this.handlerFunc,
		options:     this.cloneOptions(),
		color:       cloneBoolPtr(this.color),
		format:      this.format,
		formatSet:   this.formatSet,
	}
}

// WithGroup returns a new Logger that starts a group with the given name.
func (this *Logger) WithGroup(name string) *Logger {
	this.lock()
	defer this.unlock()
	return &Logger{
		Logger:      this.Logger.WithGroup(name),
		mu:          &sync.Mutex{},
		output:      this.output,
		handlerFunc: this.handlerFunc,
		options:     this.cloneOptions(),
		color:       cloneBoolPtr(this.color),
		format:      this.format,
		formatSet:   this.formatSet,
	}
}

// GetHandlerOptions returns a copy of the underlying slog.HandlerOptions.
func (this *Logger) GetHandlerOptions() slog.HandlerOptions {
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
	this.lock()
	defer this.unlock()
	this.options = options
	this.levelOverridden = options.Level != nil
	this.rebuildHandlerLocked()
}

// cloneOptions returns a copy of the logger's HandlerOptions.
func (this *Logger) cloneOptions() *slog.HandlerOptions {
	if this.options == nil {
		return nil
	}
	opts := *this.options
	return &opts
}
