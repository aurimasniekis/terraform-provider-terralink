package provider

import "time"

// SetPollIntervals shortens polling for in-process tests and returns a
// function restoring the defaults.
func SetPollIntervals(minimum, def time.Duration) func() {
	oldMin, oldDef := minPollInterval, defaultPollInterval
	minPollInterval, defaultPollInterval = minimum, def
	return func() { minPollInterval, defaultPollInterval = oldMin, oldDef }
}
