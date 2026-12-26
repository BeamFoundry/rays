package boot_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"reflect"
	"sync"
	"sync/atomic"
	"testing/fstest"
	"time"

	"github.com/BeamFoundry/rays/internal/boot"
	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/internal/boot/scheduler"
	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	"github.com/BeamFoundry/rays/pkg/i18n/locales"
	"github.com/BeamFoundry/rays/pkg/lang"
	"github.com/go-playground/validator/v10"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type DummyStruct struct{}

type failAfterLoggingInitFS struct {
	fs.FS
	bl *boot.BootLoader
}

func (f failAfterLoggingInitFS) Open(name string) (fs.File, error) {
	if f.bl.LoggingProperties() != nil {
		return nil, errors.New("phase 4 config reinit failed")
	}
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	return file, nil
}

var _ = BeforeSuite(func() {
	services.Get().Logger.SetOutput(GinkgoWriter)
})

var _ = Describe("BootLoader", func() {
	var bl *boot.BootLoader

	BeforeEach(func() {
		bl = boot.NewBootLoader()
		services.Get().Logger.SetOutput(GinkgoWriter)
	})

	AfterEach(func() {
		bl.Reset()
	})

	It("creates a BootLoader with default quiet logger, scheduler, and default config", func() {
		Expect(bl).NotTo(BeNil())
		Expect(bl.Logger()).NotTo(BeNil())
		Expect(bl.Scheduler()).NotTo(BeNil())
		Expect(bl.Scheduler().PoolSize()).To(Equal(scheduler.DefaultPoolSize))
		Expect(services.Get().Scheduler).NotTo(BeNil())
		Expect(services.Get().Scheduler.PoolSize()).To(Equal(scheduler.DefaultPoolSize))
		Expect(bl.Config).NotTo(BeNil())
		Expect(bl.LoggerForType(reflect.TypeFor[*DummyStruct]())).NotTo(BeNil())
	})

	It("can boot successfully with default settings", func() {
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.LoggingProperties()).NotTo(BeNil())
		Expect(bl.LoggingProperties().LogLevel().Enum).To(Equal(boot.LogLevel{}.New().INFO))
		Expect(bl.LoggingProperties().LogHandler().Enum).To(Equal(boot.LogHandler{}.New().DEFAULT))
		Expect(bl.LoggingProperties().LogColor().Enum).To(Equal(boot.LogColor{}.New().AUTO))
		Expect(bl.LoggingProperties().Color().Enum).To(Equal(boot.LogColor{}.New().AUTO))
		Expect(bl.LoggingProperties().AddSource()).To(BeTrue())
		Expect(bl.LoggingProperties().Format()).To(Equal(logger.DefaultFormat))
		Expect(bl.LoggingProperties().MapLevels()).To(BeEmpty())
		Expect(bl.SchedulerProperties()).NotTo(BeNil())
		Expect(bl.SchedulerProperties().Enabled()).To(BeTrue())
		Expect(bl.SchedulerProperties().Pool()).To(Equal(scheduler.DefaultPoolSize))
		Expect(bl.SchedulerProperties().Init().Enabled()).To(BeTrue())
		Expect(bl.SchedulerProperties().Init().ExitAfter()).To(BeFalse())
		Expect(bl.Scheduler()).NotTo(BeNil())
		Expect(bl.Scheduler().PoolSize()).To(Equal(scheduler.DefaultPoolSize))
		Expect(services.Get().Scheduler).NotTo(BeNil())
		Expect(services.Get().Scheduler.PoolSize()).To(Equal(scheduler.DefaultPoolSize))
	})

	It("can boot with custom logging properties and package-specific loggers", func() {
		cfg := map[string]any{
			"level":   "DEBUG",
			"handler": "JSON",
			"color":   "ON",
			"source":  true,
			"loggers": map[string]any{
				"github.com/BeamFoundry/rays/internal/boot/":                 "TRACE",
				"github.com/BeamFoundry/rays/internal/boot_test":             "DEBUG",
				"github.com/BeamFoundry/rays/internal/boot_test/DummyStruct": "WARN",
				"io/Reader": "ERROR",
			},
		}
		Expect(bl.LoadConfigAt(cfg, "rays.logging")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())

		Expect(bl.Logger()).NotTo(BeNil())
		Expect(services.Get().Logger).NotTo(BeNil())

		// Test LoggerForType and LoggerForClass
		lg1 := bl.LoggerForClass(&DummyStruct{})
		Expect(lg1).NotTo(BeNil())

		lg2 := bl.LoggerForType(reflect.TypeFor[*DummyStruct]())
		Expect(lg2).NotTo(BeNil())

		// Test interface-typed logger
		lgReader := bl.LoggerForType(reflect.TypeFor[io.Reader]())
		Expect(lgReader).NotTo(BeNil())

		// Test LoggerForTypes candidate order precedence
		lgTypes := bl.LoggerForTypes(reflect.TypeFor[*DummyStruct](), reflect.TypeFor[io.Reader]())
		Expect(lgTypes).NotTo(BeNil())
		Expect(lgTypes.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelWarn))

		lgTypesReversed := bl.LoggerForTypes(reflect.TypeFor[io.Reader](), reflect.TypeFor[*DummyStruct]())
		Expect(lgTypesReversed).NotTo(BeNil())
		Expect(lgTypesReversed.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelError))

		lgTypesFallback := bl.LoggerForTypes(reflect.TypeFor[*bytes.Buffer](), reflect.TypeFor[io.Reader]())
		Expect(lgTypesFallback).NotTo(BeNil())
		Expect(lgTypesFallback.GetHandlerOptions().Level.Level()).To(Equal(slog.LevelError))

		// Test non-struct pointer and non-pointer
		Expect(bl.LoggerForType(reflect.TypeFor[string]())).NotTo(BeNil())
		Expect(bl.LoggerForClass("not a struct")).NotTo(BeNil())

		// Test struct that does not match any configured logger
		Expect(bl.LoggerForClass(&bytes.Buffer{})).NotTo(BeNil())
		Expect(bl.LoggerForTypes(reflect.TypeFor[bytes.Buffer]())).NotTo(BeNil())

		// Test nil type handling
		Expect(bl.LoggerForType(nil)).NotTo(BeNil())
		Expect(bl.LoggerForTypes(nil)).NotTo(BeNil())

		// Test With and WithGroup on logging wrapper
		withLg := lg1.With("key", "val")
		Expect(withLg).NotTo(BeNil())
		withGrp := lg1.WithGroup("testgroup")
		Expect(withGrp).NotTo(BeNil())
	})

	It("supports custom logging handler set via SetLoggingHandler", func() {
		called := false
		bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			called = true
			return slog.NewTextHandler(w, opts)
		})
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(called).To(BeTrue())
	})

	It("supports CUSTOM log handler with custom format", func() {
		cfg := map[string]any{
			"handler": "CUSTOM",
			"format":  "%msg(%v)",
		}
		Expect(bl.LoadConfigAt(cfg, "rays.logging")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
	})

	It("supports all LogHandler enum values", func() {
		h := boot.LogHandler{}.New()
		for _, enumVal := range []lang.Enum[boot.LogHandler]{
			h.DEFAULT,
			h.JSON,
			h.TEXT,
			h.CUSTOM,
			h.ECS,
			h.GELF,
			h.LOGSTASH,
		} {
			handlerObj := boot.LogHandler{Enum: enumVal}
			fn := handlerObj.Handler("custom-format")
			Expect(fn).NotTo(BeNil())
			handler := fn(io.Discard, nil)
			Expect(handler).NotTo(BeNil())
		}
		// Default / invalid
		invalidHandler := boot.LogHandler{}
		Expect(invalidHandler.Handler()).To(BeNil())
	})

	It("supports all LogLevel enum values", func() {
		l := boot.LogLevel{}.New()
		Expect((&boot.LogLevel{Enum: l.TRACE}).Level()).To(Equal(LevelTrace))
		Expect((&boot.LogLevel{Enum: l.DEBUG}).Level()).To(Equal(LevelDebug))
		Expect((&boot.LogLevel{Enum: l.WARN}).Level()).To(Equal(LevelWarn))
		Expect((&boot.LogLevel{Enum: l.ERROR}).Level()).To(Equal(LevelError))
		Expect((&boot.LogLevel{Enum: l.FATAL}).Level()).To(Equal(LevelFatal))
		Expect((&boot.LogLevel{Enum: l.INFO}).Level()).To(Equal(LevelInfo))
		invalidLevel := boot.LogLevel{}
		Expect(invalidLevel.Level()).To(Equal(LevelInfo))
	})

	It("supports all LogColor enum values", func() {
		lg := logger.NewLogger()
		lg.SetOutput(GinkgoWriter)
		c := boot.LogColor{}.New()
		boot.LogColor{Enum: c.ON}.Apply(lg)
		boot.LogColor{Enum: c.OFF}.Apply(lg)
		boot.LogColor{Enum: c.AUTO}.Apply(lg)
	})

	It("returns error when phase 1 config initialization fails", func() {
		// Calling InitConfig beforehand so Boot()'s InitConfig fails with already initialized
		Expect(bl.InitConfig()).NotTo(HaveOccurred())
		err := bl.Boot()
		Expect(err).To(HaveOccurred())
	})

	It("returns error when logging properties unmarshal fails", func() {
		cfg := map[string]any{
			"source": "invalid_bool",
		}
		Expect(bl.LoadConfigAt(cfg, "rays.logging")).NotTo(HaveOccurred())
		err := bl.Boot()
		Expect(err).To(HaveOccurred())
	})

	It("returns error when configuration file contains malformed YAML during boot", func() {
		malformedFS := fstest.MapFS{
			"application.yaml": &fstest.MapFile{
				Data: []byte("invalid: [yaml: foo"),
			},
		}
		Expect(bl.AddConfigFS(malformedFS)).NotTo(HaveOccurred())
		err := bl.Boot()
		Expect(err).To(HaveOccurred())
	})

	It("returns error when phase 4 config re-initialization fails after Clear", func() {
		fsys := failAfterLoggingInitFS{
			FS: fstest.MapFS{},
			bl: bl,
		}
		Expect(bl.AddConfigFS(fsys)).NotTo(HaveOccurred())
		err := bl.Boot()
		Expect(err).To(HaveOccurred())
	})

	It("can wrap logging handlers across boot and cloned loggers", func() {
		var wrappedCalls int
		bl.WrapLoggingHandler(func(next slog.Handler) slog.Handler {
			wrappedCalls++
			return next
		})
		Expect(bl.Boot()).NotTo(HaveOccurred())
		cloned := bl.LoggerForType(nil)
		cloned.Info("hello")
		Expect(wrappedCalls).To(BeNumerically(">=", 1))
	})

	It("can boot with custom scheduler pool size", func() {
		cfg := map[string]any{
			"pool": 4,
		}
		Expect(bl.LoadConfigAt(cfg, "rays.scheduler")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.SchedulerProperties()).NotTo(BeNil())
		Expect(bl.SchedulerProperties().Pool()).To(Equal(4))
		Expect(bl.Scheduler().PoolSize()).To(Equal(4))
		Expect(services.Get().Scheduler).NotTo(BeNil())
		Expect(services.Get().Scheduler.PoolSize()).To(Equal(4))
	})

	It("returns error when scheduler properties unmarshal fails", func() {
		cfg := map[string]any{
			"pool": 0,
		}
		Expect(bl.LoadConfigAt(cfg, "rays.scheduler")).NotTo(HaveOccurred())
		err := bl.Boot()
		Expect(err).To(HaveOccurred())
	})

	It("can reset properly and restore standard-library default logger and scheduler", func() {
		Expect(bl.LoadConfigAt(map[string]any{"pool": 3}, "rays.scheduler")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
		bootedDefault := slog.Default()
		bootedRegistryScheduler := services.Get().Scheduler
		Expect(bl.Scheduler().PoolSize()).To(Equal(3))

		bl.Reset()
		Expect(bl.LoggingProperties()).To(BeNil())
		Expect(bl.SchedulerProperties()).To(BeNil())
		Expect(slog.Default()).To(Equal(bootedDefault))
		Expect(slog.Default().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(slog.Default().Enabled(context.Background(), slog.LevelError)).To(BeTrue())
		Expect(services.Get().Scheduler).NotTo(Equal(bootedRegistryScheduler))
		Expect(bl.Scheduler().PoolSize()).To(Equal(scheduler.DefaultPoolSize))
		Expect(services.Get().Scheduler.PoolSize()).To(Equal(scheduler.DefaultPoolSize))
	})

	It("proxies task scheduling and launching through TaskScheduler", func() {
		Expect(bl.Boot()).NotTo(HaveOccurred())
		ts := bl.Scheduler()
		Expect(ts.HasTasks()).To(BeFalse())
		Expect(ts.InWorker()).To(BeFalse())

		var rateRuns atomic.Int32
		Expect(ts.ScheduleTask(func() {
			rateRuns.Add(1)
		}, boot.ScheduleTypes.FIXED_RATE, "20ms")).NotTo(HaveOccurred())

		var delayRuns atomic.Int32
		Expect(ts.ScheduleTaskWithInitialDelay(func() {
			delayRuns.Add(1)
		}, boot.ScheduleTypes.FIXED_DELAY, "20ms", "10ms")).NotTo(HaveOccurred())

		Expect(ts.ScheduleTask(func() {}, boot.ScheduleTypes.CRON, "0 0 0 1 1 *")).NotTo(HaveOccurred())
		Expect(ts.ScheduleTask(func() {}, boot.ScheduleType{}, "10ms")).To(HaveOccurred())
		Expect(ts.ScheduleTaskWithInitialDelay(func() {}, boot.ScheduleTypes.FIXED_RATE, "10ms", "invalid")).To(HaveOccurred())
		Expect(ts.LaunchTask(nil)).To(HaveOccurred())
		Expect(ts.HasTasks()).To(BeTrue())

		Expect(ts.StartAsync()).To(BeTrue())
		waitDone := make(chan struct{})
		go func() {
			ts.Wait()
			close(waitDone)
		}()
		defer func() {
			ts.Stop()
			Eventually(waitDone, time.Second).Should(BeClosed())
		}()

		var launched atomic.Bool
		var inWorker atomic.Bool
		Expect(ts.LaunchTask(func() {
			inWorker.Store(ts.InWorker())
			launched.Store(true)
		})).NotTo(HaveOccurred())
		Eventually(launched.Load, time.Second, 5*time.Millisecond).Should(BeTrue())
		Expect(inWorker.Load()).To(BeTrue())

		var delayed atomic.Bool
		Expect(ts.LaunchTaskWithInitialDelay(func() {
			delayed.Store(true)
		}, "15ms")).NotTo(HaveOccurred())
		Eventually(delayed.Load, time.Second, 5*time.Millisecond).Should(BeTrue())

		Eventually(rateRuns.Load, time.Second, 5*time.Millisecond).Should(BeNumerically(">=", 2))
		Eventually(delayRuns.Load, time.Second, 5*time.Millisecond).Should(BeNumerically(">=", 2))
	})

	It("rejects a second Boot call and ignores SetLoggingHandler once booted until Reset", func() {
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.Boot()).To(HaveOccurred())

		calledAfterBoot := false
		bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			calledAfterBoot = true
			return slog.NewTextHandler(w, opts)
		})
		Expect(calledAfterBoot).To(BeFalse())

		bl.Reset()

		calledAfterReset := false
		bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
			calledAfterReset = true
			return slog.NewTextHandler(w, opts)
		})
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(calledAfterReset).To(BeTrue())
	})

	It("does not deadlock when Reset waits for a task accessing BootLoader methods", func() {
		Expect(bl.Boot()).NotTo(HaveOccurred())
		ts := bl.Scheduler()

		started := make(chan struct{})
		release := make(chan struct{})
		Expect(ts.LaunchTask(func() {
			close(started)
			<-release
			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				return slog.NewTextHandler(w, opts)
			})
			bl.WrapLoggingHandler(func(next slog.Handler) slog.Handler {
				return next
			})
			Expect(bl.Scheduler()).NotTo(BeNil())
		})).NotTo(HaveOccurred())

		startDone := make(chan struct{})
		go func() {
			ts.Start()
			close(startDone)
		}()

		Eventually(started, time.Second).Should(BeClosed())

		resetDone := make(chan struct{})
		go func() {
			bl.Reset()
			close(resetDone)
		}()

		time.Sleep(15 * time.Millisecond)
		close(release)

		Eventually(resetDone, time.Second).Should(BeClosed())
		Eventually(startDone, time.Second).Should(BeClosed())
	})

	It("proxies boot task scheduling, execution, error preservation, and IsStopped through TaskScheduler", func() {
		Expect(bl.Boot()).NotTo(HaveOccurred())
		ts := bl.Scheduler()
		Expect(ts.IsStopped()).To(BeFalse())
		Expect(ts.ScheduleBootTask(nil)).To(HaveOccurred())

		var ran atomic.Bool
		Expect(ts.ScheduleBootTask(func() lang.Error {
			ran.Store(true)
			return nil
		})).NotTo(HaveOccurred())
		Expect(ts.HasTasks()).To(BeFalse())
		Expect(ts.RunBootTasks(nil)).NotTo(HaveOccurred())
		Expect(ran.Load()).To(BeTrue())

		// Verify lang.Error returned from a boot task is preserved directly
		bl.Reset()
		Expect(bl.Boot()).NotTo(HaveOccurred())
		ts = bl.Scheduler()
		expectedErr := lang.NewError("MigrationError", "migration failed")
		Expect(ts.ScheduleBootTask(func() lang.Error {
			return expectedErr
		})).NotTo(HaveOccurred())
		gotErr := ts.RunBootTasks(nil)
		Expect(gotErr).To(Equal(expectedErr))
		Expect(gotErr.Name()).To(Equal("MigrationError"))

		// Verify panicking with a lang.Error retains panic context while preserving original Error identity and Name
		bl.Reset()
		Expect(bl.Boot()).NotTo(HaveOccurred())
		ts = bl.Scheduler()
		panickedRaysErr := lang.NewError("MigrationError", "panic migration failure")
		Expect(ts.ScheduleBootTask(func() lang.Error {
			panic(panickedRaysErr)
		})).NotTo(HaveOccurred())
		gotPanicErr := ts.RunBootTasks()
		Expect(gotPanicErr).To(HaveOccurred())
		Expect(gotPanicErr.Name()).To(Equal("PanicError"))
		Expect(gotPanicErr.Message()).To(ContainSubstring("boot task panicked"))
		Expect(errors.Is(gotPanicErr, panickedRaysErr)).To(BeTrue())
		var unwrappedCause *scheduler.BootPanicError
		Expect(errors.As(gotPanicErr, &unwrappedCause)).To(BeTrue())
		var origRaysErr lang.Error
		Expect(errors.As(unwrappedCause.Unwrap(), &origRaysErr)).To(BeTrue())
		Expect(origRaysErr).To(Equal(panickedRaysErr))
		Expect(origRaysErr.Name()).To(Equal("MigrationError"))

		// Verify standard error (e.g. canceled channel) is wrapped into lang.Error
		bl.Reset()
		Expect(bl.Boot()).NotTo(HaveOccurred())
		ts = bl.Scheduler()
		canceledCh := make(chan struct{})
		close(canceledCh)
		cancelErr := ts.RunBootTasks(canceledCh)
		Expect(cancelErr).To(HaveOccurred())

		ts.Stop()
		Expect(ts.IsStopped()).To(BeTrue())
	})

	It("activates profiles from rays.profiles.active before initializing logging and scheduler", func() {
		fsys := fstest.MapFS{
			"application.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  profiles:\n    active: dev,local\n  logging:\n    level: INFO\n  scheduler:\n    pool: 8\n"),
			},
			"application-dev.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  logging:\n    level: DEBUG\n"),
			},
			"application-local.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  scheduler:\n    pool: 3\n"),
			},
		}
		Expect(bl.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())

		Expect(bl.ActiveProfiles()).To(Equal([]string{"dev", "local"}))
		Expect(bl.LoggingProperties().LogLevel().Enum).To(Equal(boot.LogLevel{}.New().DEBUG))
		Expect(bl.SchedulerProperties().Pool()).To(Equal(3))
		Expect(bl.Scheduler().PoolSize()).To(Equal(3))
	})

	It("prioritizes SetActiveProfiles and AddOverride over rays.profiles.active during Boot", func() {
		fsys := fstest.MapFS{
			"application.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  profiles:\n    active: dev\n  scheduler:\n    pool: 8\n"),
			},
			"application-dev.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  scheduler:\n    pool: 2\n"),
			},
			"application-prod.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  scheduler:\n    pool: 6\n"),
			},
		}
		Expect(bl.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(bl.SetActiveProfiles([]string{"prod"})).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.ActiveProfiles()).To(Equal([]string{"prod"}))
		Expect(bl.SchedulerProperties().Pool()).To(Equal(6))

		bl.Reset()
		Expect(bl.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(bl.AddOverride("rays.profiles.active", "prod")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.ActiveProfiles()).To(Equal([]string{"prod"}))
		Expect(bl.SchedulerProperties().Pool()).To(Equal(6))
	})

	It("activates profiles via AddOverride during Boot even when base config has no rays.profiles.active key", func() {
		fsys := fstest.MapFS{
			"application.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  scheduler:\n    pool: 8\n"),
			},
			"application-prod.yaml": &fstest.MapFile{
				Data: []byte("rays:\n  scheduler:\n    pool: 6\n"),
			},
		}
		Expect(bl.AddConfigFS(fsys)).NotTo(HaveOccurred())
		Expect(bl.AddOverride("rays.profiles.active", "prod")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.ActiveProfiles()).To(Equal([]string{"prod"}))
		Expect(bl.SchedulerProperties().Pool()).To(Equal(6))
		Expect(bl.Scheduler().PoolSize()).To(Equal(6))
	})

	It("preserves caller LoadDefaultConfigAt precedence over embedded YAML defaults across Boot and Reset", func() {
		Expect(bl.LoadDefaultConfigAt(map[string]any{"pool": 4}, "rays.scheduler")).NotTo(HaveOccurred())
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.SchedulerProperties().Pool()).To(Equal(4))
		Expect(bl.Scheduler().PoolSize()).To(Equal(4))

		bl.Reset()
		Expect(bl.Boot()).NotTo(HaveOccurred())
		Expect(bl.SchedulerProperties().Pool()).To(Equal(4))
		Expect(bl.Scheduler().PoolSize()).To(Equal(4))
	})

	Context("Localization", func() {
		It("loads default localization.yaml bundles, sets rays.locale to en, and exposes accessors", func() {
			Expect(bl.LocaleContextHolder()).NotTo(BeNil())
			Expect(bl.MessageSource()).NotTo(BeNil())
			Expect(bl.MessageValidator()).NotTo(BeNil())
			Expect(bl.LocalizationProperties()).To(BeNil())

			Expect(bl.Boot()).NotTo(HaveOccurred())
			Expect(bl.LocalizationProperties()).NotTo(BeNil())
			Expect(bl.LocalizationProperties().Bundles()).To(HaveLen(23))
			Expect(bl.LocalizationProperties().Bundles()).To(HaveKeyWithValue(boot.Locale("en"), boot.ValidationTranslationFunction("en")))
			Expect(bl.LocalizationProperties().Bundles()).To(HaveKeyWithValue(boot.Locale("fr"), boot.ValidationTranslationFunction("fr")))
			Expect(bl.LocalizationProperties().Bundles()).To(HaveKeyWithValue(boot.Locale("hy"), boot.ValidationTranslationFunction("hy")))
			Expect(bl.LocalizationProperties().Bundles()).To(HaveKeyWithValue(boot.Locale("pt_BR"), boot.ValidationTranslationFunction("pt_BR")))
			Expect(bl.LocalizationProperties().Bundles()).To(HaveKeyWithValue(boot.Locale("zh_Hant_TW"), boot.ValidationTranslationFunction("zh_tw")))
			Expect(bl.LocalizationProperties().Messages()).To(BeEmpty())
			Expect(bl.LocaleContextHolder().Get()).To(Equal(locales.Locales.EN))
			Expect(services.Get().Localizer.Locale()).To(Equal("en"))

			// Validate a regular exported struct (no "private" tag) to verify tag and lowercase fallback
			type plainStruct struct {
				Email string `json:"email" validate:"required"`
				Count int    `validate:"gte=1"`
			}
			err := bl.MessageValidator().Validate(&plainStruct{Email: "", Count: 0})
			Expect(err).To(HaveOccurred())
			valErrs, ok := errors.AsType[validator.ValidationErrors](err)
			Expect(ok).To(BeTrue())
			translated := bl.MessageValidator().TranslateValidationErrors(valErrs)
			Expect(translated).To(HaveKeyWithValue("email", "email is a required field"))
			Expect(translated).To(HaveKeyWithValue("count", "count must be 1 or greater"))
		})

		It("marshals, unmarshals, and validates native-case Locale and ValidationTranslationFunction values", func() {
			var loc boot.Locale
			Expect(loc.UnmarshalText([]byte("fr_FR"))).To(Succeed())
			Expect(loc.String()).To(Equal("fr_FR"))
			Expect(loc.Locale()).To(Equal(locales.Locales.FR_FR))
			raw, err := loc.MarshalText()
			Expect(err).NotTo(HaveOccurred())
			Expect(string(raw)).To(Equal("fr_FR"))

			Expect(loc.UnmarshalText([]byte("FR_FR"))).To(HaveOccurred())
			Expect(boot.Locale("unknown").Locale()).To(BeNil())

			var fn boot.ValidationTranslationFunction
			Expect(fn.UnmarshalText([]byte("zh_tw"))).To(Succeed())
			Expect(fn.String()).To(Equal("zh_tw"))
			Expect(fn.Func()).NotTo(BeNil())
			rawFn, err := fn.MarshalText()
			Expect(err).NotTo(HaveOccurred())
			Expect(string(rawFn)).To(Equal("zh_tw"))

			Expect(fn.UnmarshalText([]byte("ZH_TW"))).To(HaveOccurred())
			Expect(boot.ValidationTranslationFunction("unknown").Func()).To(BeNil())
		})

		It("localizes Config validation errors using rays.locale and custom regional bundles", func() {
			Expect(bl.LoadConfigAt(map[string]any{
				"locale": "fr_FR",
				"localization": map[string]any{
					"bundles": map[string]any{
						"fr_FR": "fr",
					},
				},
				"scheduler": map[string]any{
					"pool": 0,
				},
			}, "rays")).NotTo(HaveOccurred())

			err := bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(Equal("pool doit être 1 ou plus"))

			valErr, ok := errors.AsType[*config.ValidationError](err)
			Expect(ok).To(BeTrue())
			Expect(valErr.Translations()).To(HaveKeyWithValue("pool", "pool doit être 1 ou plus"))
		})

		It("falls back to English bundle when rays.locale is not configured in bundles or messages", func() {
			Expect(bl.LoadConfigAt(map[string]any{
				"locale": "en_GB",
			}, "rays")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())
			Expect(bl.LocaleContextHolder().Get()).To(Equal(locales.Locales.EN_GB))
			Expect(bl.MessageSource().DefaultMessageBundle()).NotTo(BeNil())
		})

		It("loads rays.localization.messages and serves them through services.Get().Localizer", func() {
			messages := map[string]any{
				"en": map[string]any{
					"translation": map[string]any{
						"rays.welcome": "Welcome, {0}",
					},
					"cardinal": map[string]any{
						"rays.items": map[string]any{
							"ONE":   "{0} item",
							"OTHER": "{0} items",
						},
					},
					"ordinal": map[string]any{
						"rays.place": map[string]any{
							"ONE":   "{0}st",
							"TWO":   "{0}nd",
							"FEW":   "{0}rd",
							"OTHER": "{0}th",
						},
					},
					"ranges": map[string]any{
						"rays.span": map[string]any{
							"OTHER": "{0}-{1} items",
						},
					},
				},
				"fr": map[string]any{
					"translation": map[string]any{
						"rays.welcome": "Bienvenue, {0}",
					},
					"cardinal": map[string]any{
						"rays.items": map[string]any{
							"ONE":   "{0} élément",
							"OTHER": "{0} éléments",
						},
					},
					"ordinal": map[string]any{
						"rays.place": map[string]any{
							"ONE":   "{0}er",
							"OTHER": "{0}e",
						},
					},
					"ranges": map[string]any{
						"rays.span": map[string]any{
							"ONE":   "{0}-{1} élément",
							"OTHER": "{0}-{1} éléments",
						},
					},
				},
				"fr_CA": map[string]any{
					"translation": map[string]any{
						"rays.welcome": "Bienvenue (CA), {0}",
					},
				},
			}
			Expect(bl.LoadConfigAt(messages, "rays.localization.messages")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())
			Expect(bl.LocalizationProperties().Messages()).To(HaveLen(3))

			locSvc := services.Get().Localizer
			Expect(locSvc.Locale()).To(Equal("en"))
			Expect(locSvc.Translate("rays.welcome", "Rays")).To(Equal("Welcome, Rays"))
			Expect(locSvc.Cardinal("rays.items", 1)).To(Equal("1 item"))
			Expect(locSvc.CardinalWithPrecision("rays.items", 2, 1)).To(Equal("2.0 items"))
			Expect(locSvc.Ordinal("rays.place", 1)).To(Equal("1st"))
			Expect(locSvc.OrdinalWithPrecision("rays.place", 2, 1)).To(Equal("2.0nd"))
			Expect(locSvc.Range("rays.span", 1, 3)).To(Equal("1-3 items"))
			Expect(locSvc.RangeWithPrecision("rays.span", 1, 3, 1)).To(Equal("1.0-3.0 items"))

			// Missing keys normalize universal-translator's sentinel to services.ErrTranslationNotFound
			_, missingErr := locSvc.Translate("rays.missing")
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))
			_, missingErr = locSvc.Cardinal("rays.missing", 1)
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))
			_, missingErr = locSvc.CardinalWithPrecision("rays.missing", 1, 1)
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))
			_, missingErr = locSvc.Ordinal("rays.missing", 1)
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))
			_, missingErr = locSvc.OrdinalWithPrecision("rays.missing", 1, 1)
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))
			_, missingErr = locSvc.Range("rays.missing", 1, 2)
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))
			_, missingErr = locSvc.RangeWithPrecision("rays.missing", 1, 2, 1)
			Expect(missingErr).To(MatchError(services.ErrTranslationNotFound))

			bl.LocaleContextHolder().Set(locales.Locales.FR)
			Expect(locSvc.Locale()).To(Equal("fr"))
			Expect(locSvc.Translate("rays.welcome", "Rays")).To(Equal("Bienvenue, Rays"))
			Expect(locSvc.CardinalWithPrecision("rays.items", 2, 1)).To(Equal("2,0 éléments"))

			bl.LocaleContextHolder().Set(locales.Locales.FR_CA)
			Expect(locSvc.Locale()).To(Equal("fr_CA"))
			Expect(locSvc.Translate("rays.welcome", "Rays")).To(Equal("Bienvenue (CA), Rays"))

			bl.Reset()
			Expect(bl.LocalizationProperties()).To(BeNil())
			Expect(bl.LocaleContextHolder().Get()).To(Equal(locales.Locales.EN))
			Expect(services.Get().Localizer.Locale()).To(Equal("en"))
		})

		It("returns errors for invalid rays.locale, invalid bundle entries, invalid message locales, and translation registration failures", func() {
			// Invalid rays, rays.logging, rays.localization, and rays.scheduler section types (scalars and sequences)
			Expect(bl.LoadConfig(map[string]any{"rays": "not-a-map"})).NotTo(HaveOccurred())
			err := bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidTypeKeyError"))

			bl.Reset()
			Expect(bl.LoadConfig(map[string]any{"rays": []any{"en", "fr"}})).NotTo(HaveOccurred())
			err = bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidTypeKeyError"))

			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"logging": []any{"DEBUG"}}, "rays")).NotTo(HaveOccurred())
			err = bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidTypeKeyError"))

			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"localization": "not-a-map"}, "rays")).NotTo(HaveOccurred())
			err = bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidTypeKeyError"))

			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"localization": []any{"en", "fr"}}, "rays")).NotTo(HaveOccurred())
			err = bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidTypeKeyError"))

			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"scheduler": []any{1, 2}}, "rays")).NotTo(HaveOccurred())
			err = bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("InvalidTypeKeyError"))

			// Invalid rays.locale (string and non-string scalar)
			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"locale": "FR_FR"}, "rays")).NotTo(HaveOccurred())
			Expect(bl.Boot()).To(HaveOccurred())

			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"locale": 123}, "rays")).NotTo(HaveOccurred())
			Expect(bl.Boot()).To(HaveOccurred())

			// Invalid rays.localization.bundles translation value (string and non-string scalar)
			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"en": "EN"}, "rays.localization.bundles")).NotTo(HaveOccurred())
			Expect(bl.Boot()).To(HaveOccurred())

			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{"en": 123}, "rays.localization.bundles")).NotTo(HaveOccurred())
			Expect(bl.Boot()).To(HaveOccurred())

			// Invalid locale key in rays.localization.messages
			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{
				"FR_FR": map[string]any{
					"translation": map[string]any{"k": "v"},
				},
			}, "rays.localization.messages")).NotTo(HaveOccurred())
			err = bl.Boot()
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("IllegalArgumentError"))

			// Incomplete plural catalog in rays.localization.messages (missing OTHER rule for English cardinal)
			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{
				"en": map[string]any{
					"cardinal": map[string]any{
						"rays.incomplete": map[string]any{
							"ONE": "{0} item",
						},
					},
				},
			}, "rays.localization.messages")).NotTo(HaveOccurred())
			Expect(bl.Boot()).To(HaveOccurred())

			// Malformed template in rays.localization.messages fails during verification load
			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{
				"en": map[string]any{
					"translation": map[string]any{
						"rays.broken": "Hello {0",
					},
				},
			}, "rays.localization.messages")).NotTo(HaveOccurred())
			Expect(bl.Boot()).To(HaveOccurred())

			// Localized messages registration failure seam on the target bundle
			bl.Reset()
			Expect(bl.LoadConfigAt(map[string]any{
				"en": map[string]any{
					"translation": map[string]any{
						"rays.ok": "Hello",
					},
				},
			}, "rays.localization.messages")).NotTo(HaveOccurred())
			restoreMsgs := boot.SetLoadLocalizedMessages(func(_ i18n.LocaleMessageBundle, _ i18n.LocalizedMessages) error {
				return errors.New("message registration failed")
			})
			DeferCleanup(restoreMsgs)
			Expect(bl.Boot()).To(HaveOccurred())
			restoreMsgs()

			// Validation translation registration failure seam
			bl.Reset()
			restore := boot.SetLoadValidationTranslation(func(_ i18n.LocaleMessageBundle, _ i18n.ValidationTranslationFunction) error {
				return errors.New("translation registration failed")
			})
			defer restore()
			Expect(bl.Boot()).To(HaveOccurred())
		})

		It("builds default English localization cleanly when LocalizationProperties is nil and rejects unresolved entries", func() {
			bundle, err := boot.BuildLocalizationForTest("", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(bundle.Holder.Get()).To(Equal(locales.Locales.EN))
			Expect(bundle.Source).NotTo(BeNil())
			Expect(bundle.Validator).NotTo(BeNil())

			// Non-empty bundles without "en" still retain English fallback validator translations
			frOnlyBundle, err := boot.BuildLocalizationForTest("", boot.NewLocalizationPropertiesForTest(map[boot.Locale]boot.ValidationTranslationFunction{
				boot.Locale("fr"): boot.ValidationTranslationFunction("fr"),
			}))
			Expect(err).NotTo(HaveOccurred())
			type positive struct {
				Count int `validate:"gt=0"`
			}
			vErr := frOnlyBundle.Validator.Validate(&positive{Count: 0})
			Expect(vErr).To(HaveOccurred())
			valErrs, ok := errors.AsType[validator.ValidationErrors](vErr)
			Expect(ok).To(BeTrue())
			Expect(frOnlyBundle.Validator.TranslateValidationErrors(valErrs)).To(HaveKeyWithValue("count", "count must be greater than 0"))

			_, err = boot.BuildLocalizationForTest(boot.Locale("123"), nil)
			Expect(err).To(HaveOccurred())

			_, err = boot.BuildLocalizationForTest("", boot.NewLocalizationPropertiesForTest(map[boot.Locale]boot.ValidationTranslationFunction{
				boot.Locale("123"): boot.ValidationTranslationFunction("en"),
			}))
			Expect(err).To(HaveOccurred())

			_, err = boot.BuildLocalizationForTest("", boot.NewLocalizationPropertiesForTest(map[boot.Locale]boot.ValidationTranslationFunction{
				boot.Locale("en"): boot.ValidationTranslationFunction("123"),
			}))
			Expect(err).To(HaveOccurred())
		})
	})

	Context("LoggerForPackage", func() {
		It("synchronizes package loggers registered before Boot across SetOutput, Boot, WrapLoggingHandler, and Reset", func() {
			// Empty/whitespace/slash-only package paths fall back to the root logger
			Expect(bl.LoggerForPackage("").Handler()).To(Equal(bl.Logger().Handler()))
			Expect(bl.LoggerForPackage("  /  ").Handler()).To(Equal(bl.Logger().Handler()))

			// Register package loggers before Boot (simulating init())
			gormLg := bl.LoggerForPackage("  gorm.io/gorm/  ")
			Expect(bl.LoggerForPackage("gorm.io/gorm").Handler()).To(Equal(gormLg.Handler()))
			gormHandler := gormLg.Handler()
			derivedGorm := slog.New(gormHandler.WithAttrs([]slog.Attr{slog.String("source", "gorm")}))

			prefixLg := bl.LoggerForPackage("gorm.io/driver/sqlite")
			prefixHandler := prefixLg.Handler()

			unmatchedLg := bl.LoggerForPackage("example.com/unmatched")
			unmatchedHandler := unmatchedLg.Handler()

			// SetOutput and SetLogLevel on root logger apply immediately before Boot()
			var buf bytes.Buffer
			services.Get().Logger.SetOutput(&buf)
			services.Get().Logger.SetLogLevel(slog.LevelDebug)
			derivedGorm.Debug("pre-boot-debug")
			Expect(buf.String()).To(ContainSubstring("pre-boot-debug"))
			Expect(buf.String()).To(ContainSubstring("source=gorm"))

			// Boot with JSON handler, root INFO level, exact WARN for gorm.io/gorm, prefix DEBUG for gorm.io/
			buf.Reset()
			Expect(bl.LoadConfigAt(map[string]any{
				"level":   "INFO",
				"handler": "JSON",
				"color":   "OFF",
				"loggers": map[string]any{
					"gorm.io/":     "DEBUG",
					"gorm.io/gorm": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			Expect(gormHandler.Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(gormHandler.Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
			Expect(prefixHandler.Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
			Expect(unmatchedHandler.Enabled(context.Background(), slog.LevelDebug)).To(BeFalse())
			Expect(unmatchedHandler.Enabled(context.Background(), slog.LevelInfo)).To(BeTrue())

			derivedGorm.Info("dropped-info")
			derivedGorm.Warn("booted-warn")
			Expect(buf.String()).NotTo(ContainSubstring("dropped-info"))
			Expect(buf.String()).To(ContainSubstring(`"msg":"booted-warn"`))
			Expect(buf.String()).To(ContainSubstring(`"source":"gorm"`))

			// WrapLoggingHandler applies to already-captured package handlers
			var wrapHits atomic.Int32
			bl.WrapLoggingHandler(func(next slog.Handler) slog.Handler {
				wrapHits.Add(1)
				return next
			})
			derivedGorm.Warn("after-wrap")
			Expect(wrapHits.Load()).To(BeNumerically(">=", 1))

			// LoggerForPackage called after Boot immediately applies matching overrides and is idempotent
			lateLg := bl.LoggerForPackage("gorm.io/clause")
			Expect(lateLg.Handler().Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
			Expect(bl.LoggerForPackage("gorm.io/clause").Handler()).To(Equal(lateLg.Handler()))

			// Reset keeps package loggers registered, clears wrappers, reverts level to ERROR, and preserves output
			buf.Reset()
			bl.Reset()
			Expect(gormHandler.Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
			Expect(gormHandler.Enabled(context.Background(), slog.LevelError)).To(BeTrue())
			derivedGorm.Error("after-reset-error")
			Expect(buf.String()).To(ContainSubstring("after-reset-error"))
			Expect(buf.String()).NotTo(ContainSubstring(`"msg":`))

			// Second Boot picks up new configuration on the exact same captured handler
			buf.Reset()
			Expect(bl.LoadConfigAt(map[string]any{
				"level":   "DEBUG",
				"handler": "TEXT",
				"color":   "OFF",
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())
			Expect(gormHandler.Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
			derivedGorm.Debug("second-boot-debug")
			Expect(buf.String()).To(ContainSubstring("second-boot-debug"))
		})

		It("allows unconditional class, type, and package logger lookups inside SetLoggingHandler during Boot without recursing or deadlocking", func() {
			var clsLg, typeLg, typesLg, pkgLg, workerClsLg, workerPkgLg Logging
			var factoryCalls atomic.Int32
			var observedFormat string
			var ranWorker atomic.Bool

			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				factoryCalls.Add(1)
				// LoggingProperties is already published on first Boot
				Expect(bl.LoggingProperties()).NotTo(BeNil())
				observedFormat = bl.LoggingProperties().Format()
				// Unconditional lookups for a matched class/type override AND a package key
				clsLg = bl.LoggerForClass(&DummyStruct{})
				typeLg = bl.LoggerForType(reflect.TypeFor[*DummyStruct]())
				typesLg = bl.LoggerForTypes(reflect.TypeFor[*DummyStruct](), reflect.TypeFor[io.Reader]())
				pkgLg = bl.LoggerForPackage("gorm.io/gorm")
				// Delegating both a matching class lookup and a deferred package lookup to a worker must not recurse or deadlock
				if ranWorker.CompareAndSwap(false, true) {
					var wg sync.WaitGroup
					wg.Go(func() {
						workerClsLg = bl.LoggerForClass(&DummyStruct{})
						workerPkgLg = bl.LoggerForPackage("gorm.io/gorm")
					})
					wg.Wait()
				}
				return slog.NewTextHandler(w, opts)
			})

			Expect(bl.LoadConfigAt(map[string]any{
				"level":  "INFO",
				"format": "%level(%v) %msg(%v)",
				"loggers": map[string]any{
					"github.com/BeamFoundry/rays/internal/boot_test/DummyStruct": "ERROR",
					"gorm.io/gorm": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			Expect(factoryCalls.Load()).To(BeNumerically(">=", 1))
			Expect(observedFormat).To(Equal("%level(%v) %msg(%v)"))
			Expect(bl.LoggingProperties()).NotTo(BeNil())
			Expect(clsLg).NotTo(BeNil())
			Expect(workerClsLg).NotTo(BeNil())
			Expect(typeLg).NotTo(BeNil())
			Expect(typesLg).NotTo(BeNil())
			Expect(pkgLg).NotTo(BeNil())
			Expect(workerPkgLg).NotTo(BeNil())
			Expect(workerPkgLg.Handler()).To(Equal(pkgLg.Handler()))
			Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
		})

		It("waits for initial synchronization on concurrent first-time LoggerForPackage lookups", func() {
			blockFirst := make(chan struct{})
			releaseFirst := make(chan struct{})
			var armBlock atomic.Bool

			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				if armBlock.CompareAndSwap(true, false) {
					close(blockFirst)
					<-releaseFirst
				}
				return slog.NewTextHandler(w, opts)
			})
			Expect(bl.LoadConfigAt(map[string]any{
				"level": "INFO",
				"loggers": map[string]any{
					"example.com/concurrent": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())
			armBlock.Store(true)

			var lg1, lg2 Logging
			lg2Done := make(chan struct{})
			var wg sync.WaitGroup
			wg.Go(func() {
				lg1 = bl.LoggerForPackage("example.com/concurrent")
			})

			<-blockFirst
			wg.Go(func() {
				defer close(lg2Done)
				lg2 = bl.LoggerForPackage("example.com/concurrent")
			})

			// Second caller must wait for first caller's sync to complete before returning
			Consistently(lg2Done, 20*time.Millisecond).ShouldNot(BeClosed())

			close(releaseFirst)
			wg.Wait()

			Expect(lg1).NotTo(BeNil())
			Expect(lg2).NotTo(BeNil())
			Expect(lg1.Handler()).To(Equal(lg2.Handler()))
			Expect(lg2.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(lg2.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
		})

		It("drains and synchronizes package loggers first created inside a factory during SetOutput", func() {
			var buf bytes.Buffer
			var requestLazy atomic.Bool
			var lazyLg Logging

			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				if requestLazy.CompareAndSwap(true, false) {
					lazyLg = bl.LoggerForPackage("gorm.io/lazy")
				}
				return slog.NewTextHandler(w, opts)
			})
			Expect(bl.LoadConfigAt(map[string]any{
				"level": "INFO",
				"loggers": map[string]any{
					"gorm.io/lazy": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			requestLazy.Store(true)
			services.Get().Logger.SetOutput(&buf)

			Expect(lazyLg).NotTo(BeNil())
			Expect(lazyLg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(lazyLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())

			lazyLg.Info("dropped-lazy-info")
			lazyLg.Warn("emitted-lazy-warn")
			Expect(buf.String()).NotTo(ContainSubstring("dropped-lazy-info"))
			Expect(buf.String()).To(ContainSubstring("emitted-lazy-warn"))
		})

		It("synchronizes an in-progress LoggerForPackage registration across Boot and rejects stale overrides after Reset", func() {
			var buf bytes.Buffer
			services.Get().Logger.SetOutput(&buf)

			blockReg := make(chan struct{})
			releaseReg := make(chan struct{})
			var armBlock atomic.Bool

			services.Get().Logger.SetHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				if armBlock.CompareAndSwap(true, false) {
					close(blockReg)
					<-releaseReg
				}
				return slog.NewTextHandler(w, opts)
			})
			armBlock.Store(true)

			var pkgLg Logging
			doneReg := make(chan struct{})
			go func() {
				defer close(doneReg)
				pkgLg = bl.LoggerForPackage("gorm.io/inprogress")
			}()

			// Wait until LoggerForPackage is paused inside its initial sync
			<-blockReg

			// Boot configures JSON + root INFO + WARN override and completes syncPackageLoggers()
			Expect(bl.LoadConfigAt(map[string]any{
				"level":   "INFO",
				"handler": "JSON",
				"color":   "OFF",
				"loggers": map[string]any{
					"gorm.io/inprogress": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			// Resume LoggerForPackage; Boot's newer epoch must win (JSON + WARN)
			close(releaseReg)
			<-doneReg

			Expect(pkgLg).NotTo(BeNil())
			Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())

			buf.Reset()
			pkgLg.Info("dropped-inprogress-info")
			pkgLg.Warn("caught-up-json-warn")
			Expect(buf.String()).NotTo(ContainSubstring("dropped-inprogress-info"))
			Expect(buf.String()).To(ContainSubstring(`"msg":"caught-up-json-warn"`))

			// Reset clears the WARN override and advances the routing epoch
			bl.Reset()
			Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
			Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())
		})

		It("does not deadlock when a custom handler EnableColor re-enters LoggerForPackage for the same package", func() {
			var reentrantLg Logging
			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				return &reentrantColorHandler{
					Handler: slog.NewTextHandler(w, opts),
					onEnableColor: func() {
						reentrantLg = bl.LoggerForPackage("example.com/reentrant-color")
					},
				}
			})
			Expect(bl.LoadConfigAt(map[string]any{
				"level": "INFO",
				"loggers": map[string]any{
					"example.com/reentrant-color": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			lg := bl.LoggerForPackage("example.com/reentrant-color")
			Expect(lg).NotTo(BeNil())
			Expect(reentrantLg).NotTo(BeNil())
			Expect(lg.Handler()).To(Equal(reentrantLg.Handler()))
			Expect(lg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(lg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
		})

		It("preserves retained live loggers across factory panics and repairs the same instance on retry", func() {
			var panicOnce atomic.Bool
			var panicDirectNested atomic.Bool
			var panicDrain atomic.Bool
			var panicFactoryNested atomic.Bool
			var retainedDirectNested, retainedFactoryNested Logging

			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				if panicDirectNested.CompareAndSwap(true, false) {
					// Retain a nested handle before panicking inside direct sync
					retainedDirectNested = bl.LoggerForPackage("example.com/panic-direct-nested")
					panic("one-shot direct panic with nested entry")
				}
				if panicFactoryNested.CompareAndSwap(true, false) {
					// Retain a nested handle before panicking inside root SetOutput factory
					retainedFactoryNested = bl.LoggerForPackage("example.com/panic-factory-nested")
					panic("one-shot factory panic with nested entry")
				}
				if panicOnce.CompareAndSwap(true, false) {
					panic("one-shot drain panic")
				}
				if panicDrain.CompareAndSwap(true, false) {
					// Queue two pending package loggers, then panic on the first drain sync
					_ = bl.LoggerForPackage("example.com/panic-drain-1")
					_ = bl.LoggerForPackage("example.com/panic-drain-2")
					panicOnce.Store(true)
				}
				return slog.NewTextHandler(w, opts)
			})
			Expect(bl.LoadConfigAt(map[string]any{
				"level": "INFO",
				"loggers": map[string]any{
					"example.com/panic-direct":         "WARN",
					"example.com/panic-direct-nested":  "WARN",
					"example.com/panic-factory-nested": "WARN",
					"example.com/panic-drain-1":        "WARN",
					"example.com/panic-drain-2":        "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			// 1. Direct LoggerForPackage sync panic after retaining a nested entry
			panicDirectNested.Store(true)
			Expect(func() {
				_ = bl.LoggerForPackage("example.com/panic-direct")
			}).To(Panic())

			// 2. Root SetOutput factory panic after retaining a nested entry
			var buf1, buf2 bytes.Buffer
			panicFactoryNested.Store(true)
			Expect(func() {
				services.Get().Logger.SetOutput(&buf1)
			}).To(Panic())

			// 3. Panic while draining queued pending package syncs
			panicDrain.Store(true)
			Expect(func() {
				services.Get().Logger.SetOutput(&buf1)
			}).To(Panic())

			// Retrying repairs the exact same live loggers (including retained nested handles)
			for _, pkg := range []string{
				"example.com/panic-direct",
				"example.com/panic-direct-nested",
				"example.com/panic-factory-nested",
				"example.com/panic-drain-1",
				"example.com/panic-drain-2",
			} {
				lg := bl.LoggerForPackage(pkg)
				Expect(lg).NotTo(BeNil())
				Expect(lg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse(), pkg)
				Expect(lg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue(), pkg)
			}

			// Retained nested handles are the exact same live handlers and still receive SetOutput
			Expect(retainedDirectNested.Handler()).To(Equal(bl.LoggerForPackage("example.com/panic-direct-nested").Handler()))
			Expect(retainedFactoryNested.Handler()).To(Equal(bl.LoggerForPackage("example.com/panic-factory-nested").Handler()))
			services.Get().Logger.SetOutput(&buf2)
			retainedDirectNested.Info("dropped-retained-info")
			retainedDirectNested.Warn("repaired-retained-warn")
			Expect(buf2.String()).NotTo(ContainSubstring("dropped-retained-info"))
			Expect(buf2.String()).To(ContainSubstring("repaired-retained-warn"))

			// After Reset and re-Boot, lookups remain non-blocking
			bl.Reset()
			Expect(bl.Boot()).NotTo(HaveOccurred())
			Expect(bl.LoggerForPackage("example.com/panic-direct")).NotTo(BeNil())
		})

		It("isolates pending-entry abort cleanup to the panicking goroutine when concurrent factories overlap", func() {
			blockA := make(chan struct{})
			releaseA := make(chan struct{})
			var armA atomic.Bool
			var armPanicC atomic.Bool
			var pkgBLg Logging

			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				if armA.CompareAndSwap(true, false) {
					// Goroutine A queues package B and waits while goroutine C panics
					pkgBLg = bl.LoggerForPackage("example.com/pkg-b")
					close(blockA)
					<-releaseA
					return slog.NewTextHandler(w, opts)
				}
				if armPanicC.CompareAndSwap(true, false) {
					_ = bl.LoggerForPackage("example.com/pkg-d")
					panic("goroutine C factory panic")
				}
				return slog.NewTextHandler(w, opts)
			})
			Expect(bl.LoadConfigAt(map[string]any{
				"level": "INFO",
				"loggers": map[string]any{
					"example.com/pkg-b": "WARN",
					"example.com/pkg-d": "ERROR",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			armA.Store(true)
			var wg sync.WaitGroup
			wg.Go(func() {
				_ = bl.LoggerForPackage("example.com/pkg-a")
			})

			<-blockA

			// Goroutine C panics in its own factory; it must not abort goroutine A's pending pkg-b
			armPanicC.Store(true)
			Expect(func() {
				_ = bl.LoggerForPackage("example.com/pkg-c")
			}).To(Panic())

			// Resume goroutine A; its drain must synchronize pkg-b with its WARN override
			close(releaseA)
			wg.Wait()

			Expect(pkgBLg).NotTo(BeNil())
			Expect(pkgBLg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(pkgBLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())

			// Retrying pkg-d after goroutine C's panic repairs pkg-d with its ERROR override
			pkgDLg := bl.LoggerForPackage("example.com/pkg-d")
			Expect(pkgDLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
			Expect(pkgDLg.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())
		})

		It("claims and repairs a previously failed package entry when looked up again inside a factory", func() {
			var panicOnce atomic.Bool
			var lookupFailedInFactory atomic.Bool
			var repairedLg Logging

			bl.SetLoggingHandler(func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
				if panicOnce.CompareAndSwap(true, false) {
					panic("initial sync failure")
				}
				if lookupFailedInFactory.CompareAndSwap(true, false) {
					repairedLg = bl.LoggerForPackage("example.com/factory-retry")
				}
				return slog.NewTextHandler(w, opts)
			})
			Expect(bl.LoadConfigAt(map[string]any{
				"level": "INFO",
				"loggers": map[string]any{
					"example.com/factory-retry": "WARN",
				},
			}, "rays.logging")).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			// Fail initial registration so entry is left with synced=false, syncing=false
			panicOnce.Store(true)
			Expect(func() {
				_ = bl.LoggerForPackage("example.com/factory-retry")
			}).To(Panic())

			// Looking up that failed entry from inside a subsequent factory call must queue and repair it
			var buf bytes.Buffer
			lookupFailedInFactory.Store(true)
			services.Get().Logger.SetOutput(&buf)

			Expect(repairedLg).NotTo(BeNil())
			Expect(repairedLg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
			Expect(repairedLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
		})
	})

	Context("Services ConfigProvider and StructValidator", func() {
		It("provides config lookups, exported sub-config unmarshaling, and required-struct validation via services", func() {
			Expect(bl.LoadConfig(map[string]any{
				"app": map[string]any{
					"cache": map[string]any{
						"name":    "users",
						"retries": 3,
					},
					"bad": map[string]any{
						"retries": "not-an-int",
					},
				},
			})).NotTo(HaveOccurred())
			Expect(bl.Boot()).NotTo(HaveOccurred())

			reg := services.Get()
			Expect(reg.Config).NotTo(BeNil())
			Expect(reg.Validator).NotTo(BeNil())

			// GetConfigValue: found, missing (unwraps to ErrConfigNotFound), and invalid path.
			val, err := reg.Config.GetConfigValue("app.cache.name")
			Expect(err).NotTo(HaveOccurred())
			Expect(val).To(Equal("users"))

			_, err = reg.Config.GetConfigValue("app.cache.missing")
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, services.ErrConfigNotFound)).To(BeTrue())

			_, err = reg.Config.GetConfigValue("app..invalid")
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, services.ErrConfigNotFound)).To(BeFalse())

			// UnmarshalSubConfig: found, missing, invalid path, and conversion error.
			type nestedReq struct {
				Host string
			}
			type cacheCfg struct {
				Name    string    `config:"cacheName" private:"legacyName" validate:"required"`
				Nested  nestedReq `validate:"required"`
				Retries int       `validate:"gte=1"`
			}
			var decoded struct {
				Name    string
				Retries int
			}
			Expect(reg.Config.UnmarshalSubConfig("app.cache", &decoded)).NotTo(HaveOccurred())
			Expect(decoded.Name).To(Equal("users"))
			Expect(decoded.Retries).To(Equal(3))

			err = reg.Config.UnmarshalSubConfig("app.missing", &decoded)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, services.ErrConfigNotFound)).To(BeTrue())

			err = reg.Config.UnmarshalSubConfig("app..invalid", &decoded)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, services.ErrConfigNotFound)).To(BeFalse())

			err = reg.Config.UnmarshalSubConfig("app.bad", &decoded)
			Expect(err).To(HaveOccurred())

			// ValidateStruct: config tag precedence + required nested struct enabled.
			err = reg.Validator.ValidateStruct(&cacheCfg{})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("cacheName"))
			Expect(err.Error()).To(ContainSubstring("nested"))

			Expect(reg.Validator.ValidateStruct(&cacheCfg{
				Name:    "users",
				Nested:  nestedReq{Host: "redis"},
				Retries: 1,
			})).NotTo(HaveOccurred())
		})
	})
})

type reentrantColorHandler struct {
	slog.Handler
	onEnableColor func()
}

func (this *reentrantColorHandler) EnableColor() {
	if this.onEnableColor != nil {
		this.onEnableColor()
	}
}
