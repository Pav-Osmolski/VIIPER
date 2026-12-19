package main

import (
	"strings"
	"testing"
)

func TestDescriptionIdentifiesDistributionAndBuild(t *testing.T) {
	description := Description()
	for _, want := range []string{
		"VIIPER (DS4Windows fork)",
		"Version: " + Version + " (" + Commit + ")",
		"Source:  https://github.com/Pav-Osmolski/VIIPER",
	} {
		if !strings.Contains(description, want) {
			t.Errorf("Description() is missing %q: %q", want, description)
		}
	}
}
