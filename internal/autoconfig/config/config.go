// Package config embeds Rays's default YAML configuration files for bootstrap
// subsystems (such as logging, localization, and the task scheduler).
package config

import (
	"embed"
)

// FS contains the embedded default YAML configuration files for Rays.
//
//go:embed *.yaml
var FS embed.FS
