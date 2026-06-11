package integration_test

import (
	"os/exec"
	"testing"
)

// buildBinary builds the hyuncello-kg binary and returns its path.
func buildBinary(t *testing.T) string {
	t.Helper()
	binPath := t.TempDir() + "/hyuncello-kg"
	cmd := exec.Command("go", "build", "-o", binPath, "github.com/hyuncello/kg/cmd/hyuncello-kg")
	if err := cmd.Run(); err != nil {
		t.Fatalf("failed to build binary: %v", err)
	}
	return binPath
}

func TestVersion(t *testing.T) {
	binPath := buildBinary(t)
	cmd := exec.Command(binPath, "version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("version command failed: %v\n%s", err, out)
	}
	t.Logf("version output: %s", string(out))
}

func TestHelp(t *testing.T) {
	binPath := buildBinary(t)
	cmd := exec.Command(binPath, "--help")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("help command failed: %v\n%s", err, out)
	}
	t.Logf("help output: %s", string(out))
}

func TestStats(t *testing.T) {
	t.Skip("Requires DuckDB database")
}
