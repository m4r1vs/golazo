package data

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMockMatchdayMatches_PureAndCoversGermanLeagues(t *testing.T) {
	tmpHome := t.TempDir()
	xdgConfig := filepath.Join(tmpHome, ".config")
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)

	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("load Europe/Berlin: %v", err)
	}
	now := time.Date(2026, 11, 28, 10, 15, 0, 0, berlin)

	matches := MockMatchdayMatches(now)
	if len(matches) == 0 {
		t.Fatal("MockMatchdayMatches returned empty slice")
	}

	seenLeagues := make(map[int]bool)
	foundStPauli := false
	for _, m := range matches {
		seenLeagues[m.League.ID] = true
		if m.HomeTeam.ID == 8152 || m.AwayTeam.ID == 8152 {
			foundStPauli = true
		}
		if m.MatchTime == nil {
			t.Errorf("match %d has nil MatchTime", m.ID)
		}
	}

	for _, id := range []int{54, 146, 209} {
		if !seenLeagues[id] {
			t.Errorf("MockMatchdayMatches missing league %d", id)
		}
	}
	if !foundStPauli {
		t.Error("MockMatchdayMatches missing FC St. Pauli (ID 8152)")
	}

	for _, p := range []string{
		filepath.Join(tmpHome, ".golazo"),
		filepath.Join(xdgConfig, "golazo"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("MockMatchdayMatches unexpectedly created %s", p)
		}
	}
}
