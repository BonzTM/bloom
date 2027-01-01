package runtime

// downloadersParts is what the downloaders area builds.
type downloadersParts struct {
	gate *moduleGate
}

// downloadersModule gives releases to the download clients of the operator and follows them
// (spec 0005). A release comes from a search, so it needs the indexers. So far it has only
// its switch: its clients, routes, and workers come next.
func downloadersModule(parts downloadersParts) module {
	return module{name: moduleDownloaders, gate: parts.gate, needsModules: []string{moduleIndexers}}
}
