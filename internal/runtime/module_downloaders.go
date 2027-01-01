package runtime

import (
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/moduleswitch"
)

// downloadersParts is what the downloaders area builds.
type downloadersParts struct {
	gate *moduleGate
}

// downloadersNeeds are the modules that must be on for this one: a release comes from a search.
var downloadersNeeds = []string{moduleIndexers}

// downloadersModule gives releases to the download clients of the operator and follows them
// (spec 0005). So far it has only its switch: its clients, routes, and workers come next.
func downloadersModule(parts downloadersParts) module {
	return module{name: moduleDownloaders, gate: parts.gate, needsModules: downloadersNeeds}
}

func downloadersGate(switches core.ModuleSwitchStore) *moduleGate {
	return newModuleGate(moduleDownloaders, moduleswitch.Needing(switches, downloadersNeeds...), defaultSwitchTimings())
}
