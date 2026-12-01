package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0xjuanma/golazo/internal/api"
	"github.com/0xjuanma/golazo/internal/data"
	"github.com/0xjuanma/golazo/internal/fotmob"
)

func execTableForTest(deps tableDeps, args ...string) (stdout string, stderr string, err error) {
	cmd := newTableCmdWithDeps(deps)
	var outBuf, errBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

func buildTestTableHTML(t *testing.T, multi bool, rows []map[string]any) string {
	t.Helper()
	var tablePayload any
	if multi {
		tablePayload = []map[string]any{
			{
				"data": map[string]any{
					"tables": []map[string]any{
						{
							"leagueName": "Group A",
							"table":      map[string]any{"all": rows},
						},
					},
				},
			},
		}
	} else {
		tablePayload = []map[string]any{
			{
				"data": map[string]any{
					"table": map[string]any{"all": rows},
				},
			},
		}
	}

	payload := map[string]any{
		"props": map[string]any{
			"pageProps": map[string]any{
				"table": tablePayload,
			},
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal table payload: %v", err)
	}
	return fmt.Sprintf(`<!doctype html><html><head><script id="__NEXT_DATA__" type="application/json">%s</script></head><body></body></html>`, string(b))
}

func TestTable_FlagValidation(t *testing.T) {
	deps := tableDeps{mockData: data.MockStandings}

	cases := []struct {
		name     string
		args     []string
		wantCode int
	}{
		{"positional arg", []string{"extra"}, 2},
		{"json and plain mutually exclusive", []string{"--json", "--plain"}, 2},
		{"top negative", []string{"--top", "-1"}, 2},
		{"top over max", []string{"--top", "101"}, 2},
		{"top and team mutually exclusive", []string{"--top", "5", "--team", "St. Pauli"}, 2},
		{"timeout too small", []string{"--timeout", "500ms"}, 2},
		{"timeout too large", []string{"--timeout", "61s"}, 2},
		{"empty league", []string{"--league="}, 2},
		{"unknown league", []string{"--league", "nonexistent-league"}, 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := execTableForTest(deps, tc.args...)
			assertExitCode(t, err, tc.wantCode)
		})
	}
}

func TestTable_MockDefaultAndTeamResolution(t *testing.T) {
	deps := tableDeps{mockData: data.MockStandings}

	t.Run("default without team returns Bundesliga", func(t *testing.T) {
		out, _, err := execTableForTest(deps, "--mock", "--plain")
		assertExitCode(t, err, 0)
		if strings.Contains(out, "\x1b") {
			t.Errorf("plain output contains ANSI escapes: %q", out)
		}
		if !strings.Contains(out, "Standings: Bundesliga (Germany, 6 teams)") {
			t.Errorf("unexpected plain header: %s", out)
		}
		if !strings.Contains(out, "Bayern München") {
			t.Errorf("expected Bayern München in default Bundesliga table: %s", out)
		}
	})

	t.Run("default with team St. Pauli finds 2. Bundesliga automatically", func(t *testing.T) {
		out, _, err := execTableForTest(deps, "--mock", "--team", "St. Pauli", "--plain")
		assertExitCode(t, err, 0)
		if !strings.Contains(out, "Standings: 2. Bundesliga (Germany, 5 teams)") {
			t.Errorf("expected 2. Bundesliga header, got: %s", out)
		}
		if !strings.Contains(out, "St. Pauli") {
			t.Errorf("expected St. Pauli row, got: %s", out)
		}
		if strings.Contains(out, "Standings: Bundesliga (") {
			t.Errorf("did not expect empty Bundesliga header when auto-filtering --team: %s", out)
		}
	})

	t.Run("top limits rows in json", func(t *testing.T) {
		out, _, err := execTableForTest(deps, "--mock", "--league", "54", "--top", "3", "--json")
		assertExitCode(t, err, 0)
		var parsed tableJSONOutput
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("unmarshal json: %v\nout=%s", err, out)
		}
		if len(parsed.Tables) != 1 || parsed.Tables[0].TotalTeams != 6 || len(parsed.Tables[0].Entries) != 3 {
			t.Fatalf("unexpected json tables: %+v", parsed.Tables)
		}
	})

	t.Run("no matching team returns exit 0 cleanly", func(t *testing.T) {
		out, _, err := execTableForTest(deps, "--mock", "--team", "Atlantis FC", "--plain")
		assertExitCode(t, err, 0)
		if !strings.Contains(out, `No standings found for "Atlantis FC".`) {
			t.Errorf("unexpected empty team message: %q", out)
		}
	})
}

func TestTable_HTTPFetchAndWarnings(t *testing.T) {
	rows54 := []map[string]any{
		{"id": 9823, "name": "Bayern München", "shortName": "Bayern", "idx": 1, "played": 12, "wins": 10, "draws": 2, "losses": 0, "scoresStr": "35-10", "goalConDiff": 25, "pts": 32},
	}
	rows42 := []map[string]any{
		{"id": 9825, "name": "Arsenal", "shortName": "Arsenal", "idx": 1, "played": 5, "wins": 4, "draws": 1, "losses": 0, "scoresStr": "11-3", "goalConDiff": 8, "pts": 13},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/leagues/54":
			_, _ = w.Write([]byte(buildTestTableHTML(t, false, rows54)))
		case "/leagues/42":
			_, _ = w.Write([]byte(buildTestTableHTML(t, true, rows42)))
		case "/leagues/146":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	deps := tableDeps{
		newFetcher: func() TableFetcher {
			return fotmob.NewClientWithOptions(
				fotmob.WithPageBaseURL(srv.URL),
				fotmob.WithHTTPClient(srv.Client()),
				fotmob.WithRateLimit(0),
				fotmob.WithoutEmptyCache(),
			)
		},
	}

	t.Run("partial failure emits warning and exits 0", func(t *testing.T) {
		out, errOut, err := execTableForTest(deps, "--league", "54,146,42", "--json")
		assertExitCode(t, err, 0)
		if !strings.Contains(errOut, "Warning: league 146") {
			t.Errorf("expected warning for league 146, got stderr=%q", errOut)
		}
		var parsed tableJSONOutput
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("unmarshal json: %v", err)
		}
		if len(parsed.Tables) != 2 || len(parsed.Warnings) != 1 {
			t.Fatalf("unexpected tables/warnings: tables=%d warnings=%v", len(parsed.Tables), parsed.Warnings)
		}
	})

	t.Run("all league fetches fail exits 1", func(t *testing.T) {
		_, _, err := execTableForTest(deps, "--league", "146")
		assertExitCode(t, err, 1)
	})
}

type failingTableFetcher struct{}

func (failingTableFetcher) LeagueTable(_ context.Context, leagueID int, _ string) ([]api.LeagueTableEntry, error) {
	return nil, fmt.Errorf("boom %d", leagueID)
}

func TestTable_NoDiskWrites(t *testing.T) {
	tmpHome := t.TempDir()
	xdgConfig := filepath.Join(tmpHome, ".config")
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)

	deps := tableDeps{
		mockData:   data.MockStandings,
		newFetcher: func() TableFetcher { return failingTableFetcher{} },
	}
	_, _, err := execTableForTest(deps, "--mock", "--plain")
	assertExitCode(t, err, 0)

	for _, p := range []string{
		filepath.Join(tmpHome, ".golazo"),
		filepath.Join(xdgConfig, "golazo"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("golazo table unexpectedly created %s", p)
		}
	}
}
