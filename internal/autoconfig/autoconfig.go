package autoconfig

import (
	"embed"

	"github.com/BeamFoundry/rays/internal/container"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/tx"
)

//go:embed config/*.yaml
var configFS embed.FS

func init() {
	//nolint:errcheck // Default embedded config FS cannot fail before container initialization
	container.GetContainer().AddDefaultConfigFS(configFS)
}

// TransactionConfiguration provides default transaction Beams such as [TransactionManager].
type TransactionConfiguration struct {
	Configuration
}

var _, _ = any(&TransactionConfiguration{}).(Stereotype)

// TransactionManager provides the default [TransactionManager] Beam when none is explicitly registered.
func (this *TransactionConfiguration) TransactionManager(
	_ struct {
		ConditionalOnMissingBeam
	},
) TransactionManager {
	return DefaultTransactionManager{}.New()
}
