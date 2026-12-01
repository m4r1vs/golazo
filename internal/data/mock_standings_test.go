package data

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMockStandings_PureAndCoversGermanLeagues(t *testing.T) {
	tmpHome := t.TempDir()
	xdgConfig := filepath.Join(tmpHome, ".config")
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)

	for _, id := range []int{54, 146, 47, 87} {
		entries, ok := MockStandings(id)
		if !ok || len(entries) == 0 {
			t.Fatalf("MockStandings(%d) = (%d entries, %v), want non-empty true", id, len(entries), ok)
		}
	}

	if entries, ok := MockStandings(209); ok || len(entries) != 0 {
		t.Fatalf("MockStandings(209) = (%+v, %v), want nil false for knockout cup", entries, ok)
	}

	entries2, _ := MockStandings(146)
	foundStPauli := false
	for _, e := range entries2 {
		if e.Team.ID == 8152 {
			foundStPauli = true
			break
		}
	}
	if !foundStPauli {
		t.Error("MockStandings(146) missing FC St. Pauli (ID 8152)")
	}

	for _, p := range []string{
		filepath.Join(tmpHome, ".golazo"),
		filepath.Join(xdgConfig, "golazo"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("MockStandings unexpectedly created %s", p)
		}
	}
}
