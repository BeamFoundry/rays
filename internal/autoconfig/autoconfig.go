// Package autoconfig provides Rays's built-in auto-configuration Beams and
// embedded default YAML configuration files for bootstrap subsystems.
package autoconfig

import (
	"embed"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/tx"
)

// FS contains the embedded default YAML configuration files for Rays.
//
//go:embed config
var FS embed.FS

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
