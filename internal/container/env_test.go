package container_test

import (
	"context"
	"log/slog"
	"reflect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/testing"

	_ "github.com/BeamFoundry/rays/internal/container"
)

type LoggingConfig struct {
	level string
}

var _ = Describe("Environment", func() {
	It("can be obtained", func() {
		Expect(GetContainer().SetActiveProfiles([]string{"test"})).NotTo(HaveOccurred())
		Expect(GetContainer().LoadConfigAt(map[string]any{
			"loggers": map[string]any{
				"gorm.io/gorm": "WARN",
				"github.com/BeamFoundry/rays/internal/container_test/LoggingConfig": "ERROR",
			},
		}, "rays.logging")).NotTo(HaveOccurred())
		GetContainer().EnableScanning()
		Expect(GetContainer().Initialize()).NotTo(HaveOccurred())

		env := GetBeamDefaultInstance[Environment]()
		Expect(env.ActiveProfiles()).To(ContainElement("test"))

		level, ok := env.ConfigValue("rays.logging.level")
		Expect(ok).To(BeTrue())
		Expect(level).To(Equal("DEBUG"))

		props := &LoggingConfig{}
		Expect(env.ConfigUnmarshall("rays.logging", props)).NotTo(HaveOccurred())
		Expect(props.level).To(Equal("DEBUG"))

		clsLg := env.LoggerForClass(props)
		Expect(clsLg).NotTo(BeNil())
		Expect(clsLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeFalse())
		Expect(clsLg.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())

		typeLg := env.LoggerForType(reflect.TypeFor[*LoggingConfig]())
		Expect(typeLg).NotTo(BeNil())
		Expect(typeLg.Handler().Enabled(context.Background(), slog.LevelError)).To(BeTrue())

		pkgLg := env.LoggerForPackage("gorm.io/gorm")
		Expect(pkgLg).NotTo(BeNil())
		Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelInfo)).To(BeFalse())
		Expect(pkgLg.Handler().Enabled(context.Background(), slog.LevelWarn)).To(BeTrue())
	})
})
