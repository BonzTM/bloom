package runtime

// indexersParts is what the indexers area builds.
type indexersParts struct {
	gate *moduleGate
}

// indexersModule searches the sites that an operator adds (spec 0004). It has a switch
// and starts off. So far it has only that: its sites, routes, and workers come next.
func indexersModule(parts indexersParts) module {
	return module{name: moduleIndexers, gate: parts.gate}
}
