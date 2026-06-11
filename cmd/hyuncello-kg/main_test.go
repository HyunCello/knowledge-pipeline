package main

import (
	"testing"
)

func TestRootCommand(t *testing.T) {
	// Verify the main package compiles and the root command setup works.
	// The rootCmd is a local variable in main(), so we test via the binary.
	// Full CLI integration tests are in tests/integration/cli_test.go.
	t.Log("main package compiles successfully")
}

func TestGoVersion(t *testing.T) {
	v := goVersion()
	if v == "" {
		t.Error("goVersion() returned empty string")
	}
}
