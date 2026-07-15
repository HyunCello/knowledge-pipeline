package slack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hyuncello/kg/internal/ingest"
)

// loadRawDataForTest loads the latest Slack raw data from the workspace.
func loadRawDataForTest(t *testing.T) *RawData {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	rawDir := filepath.Join(home, ".hermes", "plugins", "hyuncello_kg", "workspace", "raw")
	rawStore := ingest.NewRawStore(rawDir)
	var rawData RawData
	if err := rawStore.LoadSourceInto("slack", "", &rawData); err != nil {
		t.Skipf("no raw data: %v", err)
	}
	return &rawData
}

func TestUnresolvedPersonsCheck(t *testing.T) {
	rawData := loadRawDataForTest(t)

	// Build resolver
	resolver := BuildResolver(rawData.Users, rawData.Channels)

	// Unresolved names from ingest log
	testNames := []string{"yoonseok1258", "bk", "2gun2", "parkbyoungseo", "doctorben168", "ksh2493", "khw", "gun", "youngday", "koide3"}

	t.Log("=== Resolve check ===")
	for _, name := range testNames {
		canonical, ok := resolver.Resolve(name)
		t.Logf("  Resolve(%q): ok=%v canonical=%s", name, ok, canonical)
	}

	t.Log("=== User list check ===")
	for _, testName := range testNames {
		for _, u := range rawData.Users {
			if u.Name == testName || u.DisplayName == testName || u.RealName == testName {
				t.Logf("  %s -> ID=%s Name=%q RealName=%q DisplayName=%q Deleted=%v",
					testName, u.ID, u.Name, u.RealName, u.DisplayName, u.Deleted)
			}
		}
	}
}
