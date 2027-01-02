package core

import "time"

// IndexerWait is how long Bloom leaves a site or a source alone after this many
// failures in a row (spec 0004).
func IndexerWait(failures int) time.Duration {
	waits := []time.Duration{1, 5, 10, 20, 40, 60}
	return waits[min(max(failures, 1), len(waits))-1] * time.Minute
}
