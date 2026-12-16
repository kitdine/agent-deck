package main

import "testing"

// The App standardizes its test HOME (dropping /private), and the product binds
// imported state to that string, so batches must use the App's form.
func TestAppPathFormMatchesTheAppStandardizedHome(t *testing.T) {
	for input, want := range map[string]string{
		"/private/tmp/agentdeck-perf.123":      "/tmp/agentdeck-perf.123",
		"/private/tmp/agentdeck-perf.123/home": "/tmp/agentdeck-perf.123/home",
		"/tmp/agentdeck-perf.123":              "/tmp/agentdeck-perf.123",
		"/private/var/folders/x":               "/private/var/folders/x",
	} {
		if got := appPathForm(input); got != want {
			t.Errorf("appPathForm(%q) = %q, want %q", input, got, want)
		}
	}
}
