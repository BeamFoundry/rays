// Package boot provides application bootstrap, configuration lifecycle
// management, and logging initialization for Rays.
package boot

import (
	"io"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/BeamFoundry/rays/internal/autoconfig"
	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/internal/boot/scheduler"
	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/timandy/routine"
)

const keyNotFoundErrorName = "KeyNotFoundError"

type logRoutingSnapshot struct {
	props   *LoggingProperties
	loggers []string
	epoch   uint64
}

// BootLoader coordinates application initialization by orchestrating configuration
// loading, logging setup, localization setup, scheduler initialization, and dependency
// service registration across bootstrap phases.
type BootLoader struct {
	localeContextHolder i18n.LocaleContextHolder
	messageSource       i18n.MessageSource
	messageValidator    i18n.MessageSourceValidator
	localizer           services.Localizer
	inHandlerFactory    routine.ThreadLocal[bool]
	*config.Config
	localizationProperties *LocalizationProperties
	schedulerProperties    *SchedulerProperties
	handler                func(io.Writer, *slog.HandlerOptions) slog.Handler
	logger                 *logger.Logger
	scheduler              *scheduler.Scheduler
	packageLoggers         map[string]*logger.Logger
	logRouting             atomic.Pointer[logRoutingSnapshot]
	routingEpoch           atomic.Uint64
	lock                   sync.Mutex
	packageLoggersMu       sync.Mutex
	booted                 atomic.Int32
}

// NewBootLoader creates and initializes a new BootLoader instance configured with
// embedded default logging, localization, and scheduler YAML files, a quiet error-level
// logger, and a default English MessageSourceValidator for initial bootstrap.
func NewBootLoader() *BootLoader {
	cfg := config.NewConfig()
	//nolint:errcheck // default embedded config FS cannot fail before initialization
	cfg.AddDefaultConfigFS(autoconfig.FS)

	quietLogger := logger.NewLogger()
	quietLogger.SetLogLevel(slog.LevelError)
	cfg.SetLogger(quietLogger)

	defaultLocalization := newDefaultLocalization()
	cfg.SetValidator(defaultLocalization.validator)

	defaultScheduler := scheduler.NewScheduler(scheduler.DefaultPoolSize)
	defaultScheduler.SetLogger(quietLogger)
	services.Register(&services.Registry{
		Logger:    quietLogger,
		Scheduler: defaultScheduler,
		Localizer: defaultLocalization.localizer,
	})

	bl := &BootLoader{
		Config:              cfg,
		localeContextHolder: defaultLocalization.holder,
		messageSource:       defaultLocalization.source,
		messageValidator:    defaultLocalization.validator,
		localizer:           defaultLocalization.localizer,
		inHandlerFactory:    routine.NewThreadLocal[bool](),
		logger:              quietLogger,
		scheduler:           defaultScheduler,
		packageLoggers:      make(map[string]*logger.Logger),
	}
	bl.routingEpoch.Store(1)
	bl.logRouting.Store(&logRoutingSnapshot{epoch: 1})
	return bl
}

func (this *BootLoader) isBooted() bool {
	return this.booted.Load() == 1
}

// SetLoggingHandler sets a custom logging handler factory function to override the
// default slog handler constructed during bootstrap. Calls after Boot are ignored.
func (this *BootLoader) SetLoggingHandler(handler func(io.Writer, *slog.HandlerOptions) slog.Handler) {
	if this.isBooted() {
		return
	}
	this.lock.Lock()
	defer this.lock.Unlock()
	this.handler = handler
}

// WrapLoggingHandler registers a wrapper function to decorate the active slog.Handler.
// Wrappers are applied in registration order around the configured logging handler,
// including any loggers already cloned for specific packages or types.
func (this *BootLoader) WrapLoggingHandler(wrapper func(slog.Handler) slog.Handler) {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.logger.WrapHandler(wrapper)
}

// LoggingProperties returns the unmarshaled logging configuration properties
// populated during the bootstrap sequence, or nil if Boot has not yet been invoked.
func (this *BootLoader) LoggingProperties() *LoggingProperties {
	return this.logRouting.Load().props
}

// LocalizationProperties returns the unmarshaled localization configuration properties
// populated during the bootstrap sequence, or nil if Boot has not yet been invoked.
func (this *BootLoader) LocalizationProperties() *LocalizationProperties {
	return this.localizationProperties
}

// LocaleContextHolder returns the Rays-scoped [i18n.LocaleContextHolder] managed by this BootLoader.
func (this *BootLoader) LocaleContextHolder() i18n.LocaleContextHolder {
	this.lock.Lock()
	defer this.lock.Unlock()
	return this.localeContextHolder
}

// MessageSource returns the Rays-scoped [i18n.MessageSource] managed by this BootLoader.
func (this *BootLoader) MessageSource() i18n.MessageSource {
	this.lock.Lock()
	defer this.lock.Unlock()
	return this.messageSource
}

// MessageValidator returns the Rays-scoped [i18n.MessageSourceValidator] managed by this BootLoader.
func (this *BootLoader) MessageValidator() i18n.MessageSourceValidator {
	this.lock.Lock()
	defer this.lock.Unlock()
	return this.messageValidator
}

// SchedulerProperties returns the unmarshaled scheduler configuration properties
// populated during the bootstrap sequence, or nil if Boot has not yet been invoked.
func (this *BootLoader) SchedulerProperties() *SchedulerProperties {
	return this.schedulerProperties
}

// Scheduler returns a TaskScheduler proxy backed by the scheduler managed by this BootLoader.
func (this *BootLoader) Scheduler() *TaskScheduler {
	this.lock.Lock()
	defer this.lock.Unlock()
	return NewTaskScheduler(this.scheduler)
}

// Boot executes the bootstrap sequence:
//  1. Initializes configuration files and profiles in a quiet phase.
//  2. Extracts and unmarshals the "rays.logging" configuration section to reconfigure the logger.
//  3. Extracts and unmarshals "rays.locale" and "rays.localization" to configure the Rays MessageSource,
//     DefaultLocaleContextHolder, and MessageSourceValidator (attached to Config).
//  4. Extracts and unmarshals the "rays.scheduler" configuration section to initialize the task scheduler.
//  5. Registers the configured logger, scheduler, and localizer in the global services registry.
//  6. Re-initializes the configuration container with full logging enabled.
//
// Returns an error if already booted or if configuration parsing or unmarshaling fails.
func (this *BootLoader) Boot() Error {
	if this.isBooted() {
		return NewError("InitializationError", "BootLoader is already booted")
	}
	this.lock.Lock()
	defer this.lock.Unlock()

	// 1. Initializing configuration in Phase 1 (quiet)
	if err := this.InitConfig(); err != nil {
		return err
	}

	// 2. Resolving root "rays" section and initializing logging properties
	var raysCfg *config.Config
	if cfg, err := this.GetMapSubConfig("rays"); err == nil {
		raysCfg = cfg
	} else if err.Name() != keyNotFoundErrorName {
		return err
	}
	if raysCfg != nil {
		if cfg, err := raysCfg.GetMapSubConfig("logging"); err == nil {
			props := &LoggingProperties{}
			if unmarshalErr := cfg.Unmarshal(props); unmarshalErr != nil {
				return unmarshalErr
			}
			level := props.LogLevel()
			this.logger.SetLogLevel(level.Level())
			if props.AddSource() {
				this.logger.AddSource()
			}
			if this.handler != nil {
				factory := this.handler
				this.logger.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
					prev := this.inHandlerFactory.Get()
					this.inHandlerFactory.Set(true)
					defer this.inHandlerFactory.Set(prev)
					return factory(w, opts)
				})
			} else if handler := props.LogHandler(); handler.Handler(props.Format()) != nil {
				this.logger.SetHandler(handler.Handler(props.Format()))
			}
			props.LogColor().Apply(this.logger)
			sortedLoggers := slices.Sorted(maps.Keys(props.MapLevels()))
			slices.Reverse(sortedLoggers)
			this.logRouting.Store(&logRoutingSnapshot{
				props:   props,
				loggers: sortedLoggers,
				epoch:   this.routingEpoch.Add(1),
			})
		} else if err.Name() != keyNotFoundErrorName {
			return err
		}
	}
	this.logger.SetDefault()
	this.syncPackageLoggers()

	// 3. Initializing localization properties ("rays.locale" and "rays.localization")
	var defaultLocale Locale
	if raysCfg != nil {
		localeProps := &raysLocaleProperties{}
		if unmarshalErr := raysCfg.Unmarshal(localeProps); unmarshalErr != nil {
			return unmarshalErr
		}
		defaultLocale = localeProps.locale
		if cfg, err := raysCfg.GetMapSubConfig("localization"); err == nil {
			this.localizationProperties = &LocalizationProperties{}
			if unmarshalErr := cfg.Unmarshal(this.localizationProperties); unmarshalErr != nil {
				return unmarshalErr
			}
		} else if err.Name() != keyNotFoundErrorName {
			return err
		}
	}
	locBundle, err := buildLocalization(defaultLocale, this.localizationProperties)
	if err != nil {
		return err
	}
	this.localeContextHolder = locBundle.holder
	this.messageSource = locBundle.source
	this.messageValidator = locBundle.validator
	this.localizer = locBundle.localizer
	this.SetValidator(this.messageValidator)

	// 4. Initializing scheduler properties from parsed config
	if cfg, err := this.GetMapSubConfig("rays.scheduler"); err == nil {
		this.schedulerProperties = &SchedulerProperties{}
		if unmarshalErr := cfg.Unmarshal(this.schedulerProperties); unmarshalErr != nil {
			return unmarshalErr
		}
		this.scheduler.Stop()
		this.scheduler = scheduler.NewScheduler(this.schedulerProperties.Pool())
		this.scheduler.SetLogger(this.logger)
	} else if err.Name() != keyNotFoundErrorName {
		return err
	}

	// 5. Register configured logger, scheduler, and localizer into services
	services.Register(&services.Registry{
		Logger:    this.logger,
		Scheduler: this.scheduler,
		Localizer: this.localizer,
	})

	// 6. Reinitialize Config with the correct parameters (Phase 4)
	this.Clear()
	this.SetLogger(this.logger)
	if err := this.InitConfig(); err != nil {
		return err
	}

	this.booted.Store(1)
	this.logger.Debug("Config, Logging, Localization & Scheduler initialized")
	return nil
}

// Logger returns the root application logger as a core.Logging instance.
func (this *BootLoader) Logger() Logging {
	return &logging{this.logger}
}

// LoggerForPackage returns a live core.Logging instance associated with the given Go
// package path. Safe to call before Boot() (e.g. from init()); its handler, output, and
// level are automatically synchronized when the BootLoader boots or resets.
func (this *BootLoader) LoggerForPackage(pkg string) Logging {
	pkg = strings.TrimRight(strings.TrimSpace(pkg), "/")
	if pkg == "" {
		return this.Logger()
	}

	this.packageLoggersMu.Lock()
	if lg, ok := this.packageLoggers[pkg]; ok {
		this.packageLoggersMu.Unlock()
		return &logging{lg}
	}
	child := this.logger.NewTrackedChild()
	this.packageLoggers[pkg] = child
	this.packageLoggersMu.Unlock()

	if !this.inHandlerFactory.Get() {
		this.syncPackageLogger(pkg, child)
	}
	return &logging{child}
}

func matchPackageLevelFromSnapshot(snap *logRoutingSnapshot, pkg string) (LogLevel, bool) {
	if snap.props == nil {
		return LogLevel{}, false
	}
	for _, level := range snap.loggers {
		if (!String(level).EndsWith("/") || !String(pkg).StartsWith(level)) && pkg != level {
			continue
		}
		return snap.props.MapLevels()[level], true
	}
	return LogLevel{}, false
}

func (this *BootLoader) snapshotPackageLoggers() map[string]*logger.Logger {
	this.packageLoggersMu.Lock()
	defer this.packageLoggersMu.Unlock()
	return maps.Clone(this.packageLoggers)
}

func (this *BootLoader) syncPackageLogger(pkg string, lg *logger.Logger) {
	snap := this.logRouting.Load()
	var levelOverride *slog.Level
	if lvl, ok := matchPackageLevelFromSnapshot(snap, pkg); ok {
		l := lvl.Level()
		levelOverride = &l
	}
	lg.SyncFromAtEpoch(this.logger, levelOverride, snap.epoch)
}

func (this *BootLoader) syncPackageLoggers() {
	for pkg, lg := range this.snapshotPackageLoggers() {
		this.syncPackageLogger(pkg, lg)
	}
}

// LoggerForClass returns a specialized core.Logging instance configured for the package
// or type of the provided struct pointer, respecting package-specific log level overrides.
func (this *BootLoader) LoggerForClass(class any) Logging {
	rtype := reflect.TypeOf(class)
	return this.LoggerForType(rtype)
}

// matchLogLevel searches the active routing snapshot for the first matching override for any of the given types,
// evaluating candidate types in the order supplied and choosing the most specific matching override.
func (this *BootLoader) matchLogLevel(types ...reflect.Type) (LogLevel, bool) {
	if this.inHandlerFactory.Get() {
		return LogLevel{}, false
	}
	snap := this.logRouting.Load()
	if snap.props == nil {
		return LogLevel{}, false
	}

	type typeInfo struct {
		pkg  string
		name string
	}

	var infos []typeInfo
	for _, rtype := range types {
		if rtype == nil {
			continue
		}
		if rtype.Kind() == reflect.Pointer && rtype.Elem().Kind() == reflect.Struct {
			infos = append(infos, typeInfo{
				pkg:  rtype.Elem().PkgPath(),
				name: rtype.Elem().PkgPath() + "/" + rtype.Elem().Name(),
			})
		} else if rtype.Kind() == reflect.Struct || rtype.Kind() == reflect.Interface {
			infos = append(infos, typeInfo{
				pkg:  rtype.PkgPath(),
				name: rtype.PkgPath() + "/" + rtype.Name(),
			})
		}
	}

	if len(infos) == 0 {
		return LogLevel{}, false
	}

	for _, info := range infos {
		for _, level := range snap.loggers {
			if (!String(level).EndsWith("/") || !String(info.pkg).StartsWith(level)) && info.pkg != level && info.name != level {
				continue
			}
			return snap.props.MapLevels()[level], true
		}
	}
	return LogLevel{}, false
}

// LoggerForType returns a specialized core.Logging instance configured for the provided
// reflect.Type, applying the most specific log level override defined for its package path or type.
func (this *BootLoader) LoggerForType(rtype reflect.Type) Logging {
	if logLevel, ok := this.matchLogLevel(rtype); ok {
		this.logger.Trace("Creating specific new logger", "type", rtype.String())
		lg := this.logger.Clone()
		lg.SetLogLevel(logLevel.Level())
		return &logging{lg}
	}
	return this.Logger()
}

// LoggerForTypes returns a specialized core.Logging instance configured for the first
// matching reflect.Type among candidate types, applying the most specific log level override.
func (this *BootLoader) LoggerForTypes(types ...reflect.Type) Logging {
	if logLevel, ok := this.matchLogLevel(types...); ok {
		this.logger.Trace("Creating specific new logger for types")
		lg := this.logger.Clone()
		lg.SetLogLevel(logLevel.Level())
		return &logging{lg}
	}
	return this.Logger()
}

// Reset restores the BootLoader, its underlying configuration container, logging,
// localization, and scheduler state back to their initial unbooted condition.
func (this *BootLoader) Reset() {
	this.lock.Lock()
	oldScheduler := this.scheduler
	this.lock.Unlock()

	// Stop running tasks without holding this.lock to prevent deadlocks if a task
	// accesses BootLoader methods while Reset is waiting for tasks to finish.
	oldScheduler.Stop()

	this.lock.Lock()
	defer this.lock.Unlock()
	this.Config.Reset()
	this.handler = nil
	this.logRouting.Store(&logRoutingSnapshot{epoch: this.routingEpoch.Add(1)})
	this.localizationProperties = nil
	this.schedulerProperties = nil
	this.logger.Reset()
	this.logger.SetLogLevel(slog.LevelError)
	this.logger.SetDefault()
	this.syncPackageLoggers()
	this.SetLogger(this.logger)

	defaultLocalization := newDefaultLocalization()
	this.localeContextHolder = defaultLocalization.holder
	this.messageSource = defaultLocalization.source
	this.messageValidator = defaultLocalization.validator
	this.localizer = defaultLocalization.localizer
	this.SetValidator(this.messageValidator)

	this.scheduler = scheduler.NewScheduler(scheduler.DefaultPoolSize)
	this.scheduler.SetLogger(this.logger)
	this.booted.Store(0)
	services.Register(&services.Registry{
		Logger:    this.logger,
		Scheduler: this.scheduler,
		Localizer: this.localizer,
	})
}
