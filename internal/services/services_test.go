package services_test

import (
	"errors"

	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/internal/boot/scheduler"
	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type stubConfigProvider struct {
	vals map[string]string
}

func (s *stubConfigProvider) GetConfigValue(path string) (string, error) {
	if v, ok := s.vals[path]; ok {
		return v, nil
	}
	return "", services.ErrConfigNotFound
}

func (s *stubConfigProvider) UnmarshalSubConfig(_ string, _ any) error {
	return nil
}

type stubValidator struct {
	err error
}

func (s *stubValidator) ValidateStruct(_ any) error {
	return s.err
}

type stubLocalizer struct {
	locale string
}

func (s *stubLocalizer) Locale() string                                    { return s.locale }
func (s *stubLocalizer) Translate(key string, _ ...string) (string, error) { return key, nil }
func (s *stubLocalizer) Cardinal(key string, _ float64) (string, error)    { return key, nil }
func (s *stubLocalizer) CardinalWithPrecision(key string, _ float64, _ uint64) (string, error) {
	return key, nil
}
func (s *stubLocalizer) Ordinal(key string, _ float64) (string, error) { return key, nil }
func (s *stubLocalizer) OrdinalWithPrecision(key string, _ float64, _ uint64) (string, error) {
	return key, nil
}
func (s *stubLocalizer) Range(key string, _, _ float64) (string, error) { return key, nil }
func (s *stubLocalizer) RangeWithPrecision(key string, _, _ float64, _ uint64) (string, error) {
	return key, nil
}

var _ = Describe("Services", func() {
	AfterEach(func() {
		services.Reset()
	})

	It("returns a non-nil registry with fallback services by default", func() {
		reg := services.Get()
		Expect(reg).NotTo(BeNil())
		Expect(reg.Logger).NotTo(BeNil())
		Expect(reg.Scheduler).NotTo(BeNil())
		Expect(reg.Localizer).NotTo(BeNil())
		Expect(reg.Localizer.Locale()).To(Equal(""))
		Expect(reg.Config).NotTo(BeNil())
		Expect(reg.Validator).To(BeNil())

		_, err := reg.Config.GetConfigValue("any.key")
		Expect(err).To(MatchError(services.ErrConfigNotFound))
		Expect(reg.Config.UnmarshalSubConfig("any.section", &struct{}{})).To(MatchError(services.ErrConfigNotFound))

		_, err = reg.Localizer.Translate("welcome")
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
		_, err = reg.Localizer.Cardinal("days", 1)
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
		_, err = reg.Localizer.CardinalWithPrecision("days", 1, 1)
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
		_, err = reg.Localizer.Ordinal("rank", 1)
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
		_, err = reg.Localizer.OrdinalWithPrecision("rank", 1, 1)
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
		_, err = reg.Localizer.Range("span", 1, 2)
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
		_, err = reg.Localizer.RangeWithPrecision("span", 1, 2, 1)
		Expect(err).To(MatchError(services.ErrTranslationNotFound))
	})

	It("allows registering a custom registry and defaults nil Localizer to noop", func() {
		customLogger := logger.NewLogger()
		customLogger.SetLogLevel(logger.LevelWarn)
		customScheduler := scheduler.NewScheduler(4)
		customLocalizer := &stubLocalizer{locale: "fr"}
		customConfig := &stubConfigProvider{vals: map[string]string{"a.b": "42"}}
		customValidator := &stubValidator{err: errors.New("boom")}
		services.Register(&services.Registry{
			Logger:    customLogger,
			Scheduler: customScheduler,
			Localizer: customLocalizer,
			Config:    customConfig,
			Validator: customValidator,
		})
		Expect(services.Get().Logger).To(Equal(customLogger))
		Expect(services.Get().Scheduler).To(Equal(customScheduler))
		Expect(services.Get().Localizer).To(Equal(customLocalizer))
		Expect(services.Get().Localizer.Locale()).To(Equal("fr"))
		Expect(services.Get().Config).To(Equal(customConfig))
		Expect(services.Get().Validator).To(Equal(customValidator))
		val, err := services.Get().Config.GetConfigValue("a.b")
		Expect(err).NotTo(HaveOccurred())
		Expect(val).To(Equal("42"))
		Expect(services.Get().Validator.ValidateStruct(&struct{}{})).To(MatchError("boom"))

		services.Register(&services.Registry{
			Logger:    customLogger,
			Scheduler: customScheduler,
		})
		Expect(services.Get().Localizer).NotTo(BeNil())
		Expect(services.Get().Localizer.Locale()).To(Equal(""))
		Expect(services.Get().Config).NotTo(BeNil())
		_, err = services.Get().Config.GetConfigValue("a.b")
		Expect(err).To(MatchError(services.ErrConfigNotFound))
		Expect(services.Get().Validator).To(BeNil())
	})

	It("ignores nil registrations", func() {
		regBefore := services.Get()
		services.Register(nil)
		Expect(services.Get()).To(Equal(regBefore))
	})

	It("can be reset to defaults", func() {
		customLogger := logger.NewLogger()
		customScheduler := scheduler.NewScheduler(2)
		customLocalizer := &stubLocalizer{locale: "en"}
		services.Register(&services.Registry{
			Logger:    customLogger,
			Scheduler: customScheduler,
			Localizer: customLocalizer,
		})
		Expect(services.Get().Logger).To(Equal(customLogger))
		Expect(services.Get().Scheduler).To(Equal(customScheduler))
		Expect(services.Get().Localizer).To(Equal(customLocalizer))

		services.Reset()
		Expect(services.Get().Logger).NotTo(Equal(customLogger))
		Expect(services.Get().Logger).NotTo(BeNil())
		Expect(services.Get().Scheduler).NotTo(Equal(customScheduler))
		Expect(services.Get().Scheduler).NotTo(BeNil())
		Expect(services.Get().Localizer).NotTo(Equal(customLocalizer))
		Expect(services.Get().Localizer).NotTo(BeNil())
	})
})
