package autoconfig

import (
	"context"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	autoconfigcfg "github.com/BeamFoundry/rays/internal/autoconfig/config"
	"github.com/BeamFoundry/rays/internal/boot"
	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/internal/container"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	. "github.com/BeamFoundry/rays/pkg/testing"
	. "github.com/BeamFoundry/rays/pkg/tx"
)

func TestAutoconfig(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Internal/Autoconfig Suite")
}

type customTransactionManager struct {
	*DefaultTransactionManager
}

var _ = Describe("DefaultConfiguration", func() {
	It("automatically provides TransactionManager Beam when scanning is enabled", func() {
		GetContainer().EnableScanning()
		Expect(GetContainer().Initialize()).To(Succeed())

		txMgr := GetBeamDefaultInstance[TransactionManager]()
		Expect(txMgr).NotTo(BeNil())
		Expect(txMgr.GetContext()).To(Equal(context.Background()))
		Expect(txMgr.Transactional(func() Error {
			Expect(txMgr.IsActive()).To(BeTrue())
			return nil
		})).To(Succeed())
	})

	It("backs off when a custom TransactionManager Beam is already registered", func() {
		custom := &customTransactionManager{
			DefaultTransactionManager: DefaultTransactionManager{}.New(),
		}
		AddBeamFor(custom)
		GetContainer().EnableScanning()
		Expect(GetContainer().Initialize()).To(Succeed())

		txMgr := GetBeamDefaultInstance[TransactionManager]()
		Expect(txMgr).To(BeIdenticalTo(custom))
	})

	It("constructs TransactionManager directly via TransactionConfiguration.TransactionManager", func() {
		cfg := &TransactionConfiguration{}
		mgr := cfg.TransactionManager(struct {
			ConditionalOnMissingBeam
		}{})
		Expect(mgr).NotTo(BeNil())
	})

	It("parses embedded internal/autoconfig/config YAML files into LoggingProperties and SchedulerProperties with default values", func() {
		// Verify embedded YAML directly on an empty Config
		cfg := config.NewConfig()
		Expect(cfg.AddDefaultConfigFS(autoconfigcfg.FS)).To(Succeed())
		Expect(cfg.InitConfig()).To(Succeed())

		schedSub, err := cfg.GetSubConfig("rays.scheduler")
		Expect(err).NotTo(HaveOccurred())
		directProps := &boot.SchedulerProperties{}
		Expect(schedSub.Unmarshal(directProps)).To(Succeed())
		Expect(directProps.Enabled()).To(BeTrue())
		Expect(directProps.Pool()).To(Equal(10))
		Expect(directProps.Init().Enabled()).To(BeTrue())
		Expect(directProps.Init().ExitAfter()).To(BeFalse())

		logSub, err := cfg.GetSubConfig("rays.logging")
		Expect(err).NotTo(HaveOccurred())
		directLogProps := &boot.LoggingProperties{}
		Expect(logSub.Unmarshal(directLogProps)).To(Succeed())
		Expect(directLogProps.LogHandler().Enum).To(Equal(boot.LogHandler{}.New().DEFAULT))
		Expect(directLogProps.LogLevel().Enum).To(Equal(boot.LogLevel{}.New().INFO))
		Expect(directLogProps.AddSource()).To(BeTrue())
		Expect(directLogProps.Format()).To(Equal(logger.DefaultFormat))
		Expect(directLogProps.LogColor().Enum).To(Equal(boot.LogColor{}.New().AUTO))

		// Verify scanned ConfigurationProperties Beam inside Container
		GetContainer().EnableScanning()
		Expect(GetContainer().Initialize()).To(Succeed())

		props := GetBeamDefaultInstance[*container.SchedulerProperties]()
		Expect(props).NotTo(BeNil())
		Expect(props.Enabled()).To(BeTrue())
		Expect(props.Pool()).To(Equal(10))
		Expect(props.Init().Enabled()).To(BeTrue())
		Expect(props.Init().ExitAfter()).To(BeFalse())
	})

	It("allows overriding scheduler and init properties via AddOverride (including lowercase env-style keys)", func() {
		Expect(GetContainer().AddOverride("rays.scheduler.enabled", "false")).To(Succeed())
		Expect(GetContainer().AddOverride("rays.scheduler.pool", "4")).To(Succeed())
		Expect(GetContainer().AddOverride("rays.scheduler.init.enabled", "false")).To(Succeed())
		Expect(GetContainer().AddOverride("rays.scheduler.init.exitafter", "true")).To(Succeed())

		GetContainer().EnableScanning()
		Expect(GetContainer().Initialize()).To(Succeed())

		props := GetBeamDefaultInstance[*container.SchedulerProperties]()
		Expect(props.Enabled()).To(BeFalse())
		Expect(props.Pool()).To(Equal(4))
		Expect(props.Init().Enabled()).To(BeFalse())
		Expect(props.Init().ExitAfter()).To(BeTrue())
	})
})
