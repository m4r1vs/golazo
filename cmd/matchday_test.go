package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xjuanma/golazo/internal/api"
	"github.com/0xjuanma/golazo/internal/data"
	"github.com/0xjuanma/golazo/internal/fotmob"
)

func execMatchdayForTest(deps matchdayDeps, args ...string) (stdout string, stderr string, err error) {
	cmd := newMatchdayCmdWithDeps(deps)
	var outBuf, errBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

func assertExitCode(t *testing.T, err error, want int) {
	t.Helper()
	if want == 0 {
		if err != nil {
			t.Fatalf("expected nil error (exit 0), got %v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("expected exit code %d, got nil error", want)
	}
	var ee *exitError
	code := 1
	if errors.As(err, &ee) && ee.code != 0 {
		code = ee.code
	}
	if code != want {
		t.Fatalf("exit code = %d, want %d (err=%v)", code, want, err)
	}
}

type fixtureMatchSpec struct {
	id        string
	round     string
	homeID    string
	homeName  string
	homeShort string
	awayID    string
	awayName  string
	awayShort string
	utcTime   string
	started   *bool
	finished  *bool
	cancelled *bool
	reason    map[string]string
	liveTime  string
	scoreStr  string
	pageURL   string
}

func buildTestLeagueHTML(t *testing.T, leagueID int, name, country, countryCode string, matches []fixtureMatchSpec) string {
	t.Helper()
	rawMatches := make([]map[string]any, 0, len(matches))
	for _, m := range matches {
		st := map[string]any{
			"utcTime": m.utcTime,
		}
		if m.started != nil {
			st["started"] = *m.started
		}
		if m.finished != nil {
			st["finished"] = *m.finished
		}
		if m.cancelled != nil {
			st["cancelled"] = *m.cancelled
		}
		if m.reason != nil {
			st["reason"] = m.reason
		}
		if m.liveTime != "" {
			st["liveTime"] = map[string]string{"short": m.liveTime}
		}
		if m.scoreStr != "" {
			st["scoreStr"] = m.scoreStr
		}
		rawMatches = append(rawMatches, map[string]any{
			"id":    m.id,
			"round": m.round,
			"home": map[string]string{
				"id":        m.homeID,
				"name":      m.homeName,
				"shortName": m.homeShort,
			},
			"away": map[string]string{
				"id":        m.awayID,
				"name":      m.awayName,
				"shortName": m.awayShort,
			},
			"status":  st,
			"pageUrl": m.pageURL,
		})
	}

	payload := map[string]any{
		"props": map[string]any{
			"pageProps": map[string]any{
				"details": map[string]any{
					"id":          leagueID,
					"name":        name,
					"country":     country,
					"countryCode": countryCode,
				},
				"fixtures": map[string]any{
					"allMatches": rawMatches,
				},
			},
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	return fmt.Sprintf(`<!doctype html><html><head><script id="__NEXT_DATA__" type="application/json">%s</script></head></html>`, string(b))
}

func boolP(b bool) *bool { return &b }

func TestMatchday_FlagValidationAndExitCodes(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	deps := matchdayDeps{
		now:      func() time.Time { return time.Date(2026, 11, 28, 10, 0, 0, 0, berlin) },
		location: func() *time.Location { return berlin },
	}

	tests := []struct {
		name string
		args []string
		code int
	}{
		{"json and plain mutually exclusive", []string{"--mock", "--json", "--plain"}, 2},
		{"days zero", []string{"--mock", "--days", "0"}, 2},
		{"days negative", []string{"--mock", "--days", "-1"}, 2},
		{"days over 31", []string{"--mock", "--days", "32"}, 2},
		{"invalid date text", []string{"--mock", "--date", "next-week"}, 2},
		{"invalid calendar date", []string{"--mock", "--date", "2026-02-30"}, 2},
		{"non-padded date", []string{"--mock", "--date", "2026-11-5"}, 2},
		{"empty date", []string{"--mock", "--date", ""}, 2},
		{"unknown league name", []string{"--mock", "--league", "nonexistent-league"}, 2},
		{"unknown league id", []string{"--mock", "--league", "999999"}, 2},
		{"empty league flag", []string{"--mock", "--league", ""}, 2},
		{"unknown flag", []string{"--mock", "--bogus-flag"}, 2},
		{"unexpected positional arg", []string{"--mock", "extra"}, 2},
		{"empty matchday returns 0", []string{"--mock", "--team", "NonexistentClubXYZ"}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, runErr := execMatchdayForTest(deps, tt.args...)
			assertExitCode(t, runErr, tt.code)
		})
	}
}

func TestMatchday_ResolveLeaguesAndCollisionAvoidance(t *testing.T) {
	tests := []struct {
		name    string
		tokens  []string
		wantIDs []int
		wantErr bool
	}{
		{"default German leagues", []string{"54", "146", "209"}, []int{54, 146, 209}, false},
		{"bundesliga does not collide with Austrian or 2. Bundesliga", []string{"bundesliga"}, []int{54}, false},
		{"buli alias", []string{"BuLi"}, []int{54}, false},
		{"2. bundesliga dotted", []string{"2. Bundesliga"}, []int{146}, false},
		{"2-bundesliga hyphenated", []string{"2-bundesliga"}, []int{146}, false},
		{"dfb-pokal", []string{"dfb-pokal"}, []int{209}, false},
		{"pokal alias", []string{"pokal"}, []int{209}, false},
		{"austrian bundesliga exact", []string{"Austrian Bundesliga"}, []int{38}, false},
		{"ucl alias", []string{"ucl"}, []int{42}, false},
		{"deduplicate preserving order", []string{"54", "bundesliga", "209", "dfb-pokal", "146"}, []int{54, 209, 146}, false},
		{"empty token", []string{"54", " "}, nil, true},
		{"unknown ID", []string{"1234567"}, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveLeagues(tt.tokens)
			if (err != nil) != tt.wantErr {
				t.Fatalf("resolveLeagues(%v) err = %v, wantErr = %v", tt.tokens, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.wantIDs) {
				t.Fatalf("len = %d (%+v), want %d (%v)", len(got), got, len(tt.wantIDs), tt.wantIDs)
			}
			for i, wantID := range tt.wantIDs {
				if got[i].ID != wantID {
					t.Errorf("got[%d].ID = %d, want %d", i, got[i].ID, wantID)
				}
			}
		})
	}
}

func TestMatchday_TeamMatching(t *testing.T) {
	stPauliFotmob := api.Team{ID: 8152, Name: "St. Pauli", ShortName: "St. Pauli"}
	stPauliFull := api.Team{ID: 8152, Name: "FC St. Pauli", ShortName: "St. Pauli"}
	paulista := api.Team{ID: 7777, Name: "Paulista FC", ShortName: "Paulista"}
	bayern := api.Team{ID: 9823, Name: "FC Bayern München", ShortName: "Bayern"}
	koeln := api.Team{ID: 8722, Name: "1. FC Köln", ShortName: "Köln"}
	bayer := api.Team{ID: 8178, Name: "Bayer Leverkusen", ShortName: "Leverkusen"}

	tests := []struct {
		name  string
		team  api.Team
		query string
		want  bool
	}{
		{"St. Pauli exact", stPauliFotmob, "St. Pauli", true},
		{"FC St. Pauli against St. Pauli", stPauliFotmob, "FC St. Pauli", true},
		{"fc st pauli lowercase", stPauliFotmob, "fc st pauli", true},
		{"st pauli", stPauliFotmob, "st pauli", true},
		{"st.pauli no space", stPauliFotmob, "st.pauli", true},
		{"pauli token", stPauliFotmob, "pauli", true},
		{"numeric ID 8152", stPauliFotmob, "8152", true},
		{"St. Pauli against FC St. Pauli", stPauliFull, "St. Pauli", true},
		{"pauli must NOT match Paulista", paulista, "pauli", false},
		{"St. Pauli must NOT match Paulista", paulista, "St. Pauli", false},
		{"Bayern with umlaut", bayern, "Bayern München", true},
		{"Bayern ASCII folded", bayern, "Bayern Munchen", true},
		{"FC Bayern", bayern, "FC Bayern", true},
		{"Bayer does not match Bayern", bayern, "Bayer", false},
		{"Bayer matches Bayer Leverkusen", bayer, "Bayer", true},
		{"1. FC Köln exact", koeln, "1. FC Köln", true},
		{"Koln folded without prefix", koeln, "Koln", true},
		{"Köln without prefix", koeln, "Köln", true},
		{"empty query matches all", paulista, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := matchTeamQuery(tt.team, tt.query)
			if got != tt.want {
				t.Errorf("matchTeamQuery(%+v, %q) = %v, want %v", tt.team, tt.query, got, tt.want)
			}
		})
	}
}

func TestMatchday_TimezoneBoundariesAndSingleFetchPerLeague(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}

	var calls54, calls146 atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/leagues/54":
			calls54.Add(1)
			html := buildTestLeagueHTML(t, 54, "Bundesliga", "Germany", "GER", []fixtureMatchSpec{
				// 2026-11-28 22:30Z = 2026-11-28 23:30 CET (belongs to Nov 28 local, NOT Nov 29)
				{
					id: "101", round: "12",
					homeID: "9823", homeName: "Bayern München", homeShort: "Bayern",
					awayID: "9789", awayName: "Borussia Dortmund", awayShort: "Dortmund",
					utcTime: "2026-11-28T22:30:00Z", started: boolP(false), finished: boolP(false),
					pageURL: "/matches/bayern-vs-bvb/x101#101",
				},
				// 2026-11-28 23:30Z = 2026-11-29 00:30 CET (belongs to Nov 29 local, NOT Nov 28)
				{
					id: "102", round: "12",
					homeID: "8178", homeName: "Bayer Leverkusen", homeShort: "Leverkusen",
					awayID: "178475", awayName: "RB Leipzig", awayShort: "Leipzig",
					utcTime: "2026-11-28T23:30:00Z", started: boolP(false), finished: boolP(false),
					pageURL: "/matches/b04-vs-rbl/x102#102",
				},
				// 2026-08-14 22:30Z = 2026-08-15 00:30 CEST (summer DST boundary -> Aug 15 local)
				{
					id: "103", round: "1",
					homeID: "8358", homeName: "SC Freiburg", homeShort: "Freiburg",
					awayID: "10269", awayName: "VfB Stuttgart", awayShort: "Stuttgart",
					utcTime: "2026-08-14T22:30:00Z", started: boolP(true), finished: boolP(true),
					scoreStr: "2 - 2",
					pageURL:  "/matches/scf-vs-vfb/x103#103",
				},
			})
			_, _ = w.Write([]byte(html))
		case "/leagues/146":
			calls146.Add(1)
			html := buildTestLeagueHTML(t, 146, "2. Bundesliga", "Germany", "GER", []fixtureMatchSpec{
				// 2026-11-30 19:30Z = 2026-11-30 20:30 CET
				{
					id: "201", round: "13",
					homeID: "8480", homeName: "Dynamo Dresden", homeShort: "Dresden",
					awayID: "8152", awayName: "St. Pauli", awayShort: "St. Pauli",
					utcTime: "2026-11-30T19:30:00Z", started: boolP(false), finished: boolP(false),
					pageURL: "/matches/dresden-vs-st-pauli/x201#201",
				},
			})
			_, _ = w.Write([]byte(html))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	deps := matchdayDeps{
		now:      func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, berlin) },
		location: func() *time.Location { return berlin },
		newFetcher: func() MatchFetcher {
			return fotmob.NewClientWithOptions(
				fotmob.WithPageBaseURL(srv.URL),
				fotmob.WithHTTPClient(srv.Client()),
				fotmob.WithRateLimit(0),
				fotmob.WithoutEmptyCache(),
			)
		},
	}

	// 1) Nov 28 CET includes 23:30 CET (22:30Z) and excludes 00:30 CET Nov 29 (23:30Z)
	out, _, err := execMatchdayForTest(deps, "--league", "54", "--date", "2026-11-28", "--json")
	assertExitCode(t, err, 0)
	var nov28 matchdayJSONOutput
	if err := json.Unmarshal([]byte(out), &nov28); err != nil {
		t.Fatalf("unmarshal nov28 JSON: %v\n%s", err, out)
	}
	if len(nov28.Matches) != 1 || nov28.Matches[0].ID != 101 || nov28.Matches[0].KickoffTime != "23:30" {
		t.Fatalf("Nov 28 matches = %+v, want single match 101 at 23:30 CET", nov28.Matches)
	}

	// 2) Nov 29 CET includes 00:30 CET (23:30Z)
	out, _, err = execMatchdayForTest(deps, "--league", "54", "--date", "2026-11-29", "--json")
	assertExitCode(t, err, 0)
	var nov29 matchdayJSONOutput
	if err := json.Unmarshal([]byte(out), &nov29); err != nil {
		t.Fatalf("unmarshal nov29 JSON: %v", err)
	}
	if len(nov29.Matches) != 1 || nov29.Matches[0].ID != 102 || nov29.Matches[0].KickoffTime != "00:30" {
		t.Fatalf("Nov 29 matches = %+v, want single match 102 at 00:30 CET", nov29.Matches)
	}

	// 3) Aug 15 CEST (22:30Z on Aug 14 = 00:30 CEST on Aug 15)
	out, _, err = execMatchdayForTest(deps, "--league", "54", "--date", "2026-08-15", "--json")
	assertExitCode(t, err, 0)
	var aug15 matchdayJSONOutput
	if err := json.Unmarshal([]byte(out), &aug15); err != nil {
		t.Fatalf("unmarshal aug15 JSON: %v", err)
	}
	if len(aug15.Matches) != 1 || aug15.Matches[0].ID != 103 || aug15.Matches[0].KickoffTime != "00:30" {
		t.Fatalf("Aug 15 CEST matches = %+v, want match 103 at 00:30", aug15.Matches)
	}
	if aug15.Query.Timezone != "CEST" {
		t.Errorf("Aug 15 timezone = %q, want CEST", aug15.Query.Timezone)
	}

	// 4) --days 3 across leagues 54,146 fetches each league ONCE only!
	calls54.Store(0)
	calls146.Store(0)
	out, _, err = execMatchdayForTest(deps, "--league", "54,146", "--date", "2026-11-28", "--days", "3", "--json")
	assertExitCode(t, err, 0)
	if calls54.Load() != 1 || calls146.Load() != 1 {
		t.Fatalf("HTTP calls for --days 3: league54=%d, league146=%d; want 1 each", calls54.Load(), calls146.Load())
	}
	var multi matchdayJSONOutput
	if err := json.Unmarshal([]byte(out), &multi); err != nil {
		t.Fatalf("unmarshal multi JSON: %v", err)
	}
	if len(multi.Matches) != 3 {
		t.Fatalf("multi matches len = %d, want 3", len(multi.Matches))
	}
	if multi.Matches[0].ID != 101 || multi.Matches[1].ID != 102 || multi.Matches[2].ID != 201 {
		t.Errorf("multi match order = [%d, %d, %d], want [101, 102, 201]",
			multi.Matches[0].ID, multi.Matches[1].ID, multi.Matches[2].ID)
	}
}

func TestMatchday_AllStatusesJSONAndPlainAndPartialErrors(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/leagues/146":
			html := buildTestLeagueHTML(t, 146, "2. Bundesliga", "Germany", "GER", []fixtureMatchSpec{
				{
					id: "1", round: "13",
					homeID: "8152", homeName: "St. Pauli", homeShort: "St. Pauli",
					awayID: "8480", awayName: "Dynamo Dresden", awayShort: "Dresden",
					utcTime: "2026-11-28T12:00:00Z", started: boolP(false), finished: boolP(false),
					pageURL: "/matches/pauli-dresden/m1#1",
				},
				{
					id: "2", round: "13",
					homeID: "9904", homeName: "Hannover 96", homeShort: "Hannover",
					awayID: "10189", awayName: "Schalke 04", awayShort: "Schalke",
					utcTime: "2026-11-28T13:00:00Z", started: boolP(true), finished: boolP(false),
					liveTime: "67'", scoreStr: "2 - 1",
					pageURL: "/matches/h96-s04/m2#2",
				},
				{
					id: "3", round: "13",
					homeID: "9790", homeName: "Hamburger SV", homeShort: "HSV",
					awayID: "8194", awayName: "Fortuna Düsseldorf", awayShort: "Düsseldorf",
					utcTime: "2026-11-28T11:00:00Z", started: boolP(true), finished: boolP(true),
					scoreStr: "0 - 0",
					pageURL:  "/matches/hsv-f95/m3#3",
				},
				{
					id: "4", round: "13",
					homeID: "8177", homeName: "Hertha BSC", homeShort: "Hertha",
					awayID: "8295", awayName: "Karlsruher SC", awayShort: "Karlsruhe",
					utcTime: "2026-11-28T14:00:00Z", cancelled: boolP(true),
					reason:  map[string]string{"short": "PP", "shortKey": "postponed", "long": "Postponed", "longKey": "postponed"},
					pageURL: "/matches/bsc-ksc/m4#4",
				},
				{
					id: "5", round: "13",
					homeID: "8180", homeName: "1. FC Nürnberg", homeShort: "Nürnberg",
					awayID: "8181", awayName: "Greuther Fürth", awayShort: "Fürth",
					utcTime: "2026-11-28T15:00:00Z", cancelled: boolP(true),
					pageURL: "/matches/fcn-sgf/m5#5",
				},
			})
			_, _ = w.Write([]byte(html))
		case "/leagues/54":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	deps := matchdayDeps{
		now:      func() time.Time { return time.Date(2026, 11, 28, 10, 0, 0, 0, berlin) },
		location: func() *time.Location { return berlin },
		newFetcher: func() MatchFetcher {
			return fotmob.NewClientWithOptions(
				fotmob.WithPageBaseURL(srv.URL),
				fotmob.WithHTTPClient(srv.Client()),
				fotmob.WithRateLimit(0),
				fotmob.WithoutEmptyCache(),
			)
		},
	}

	// All leagues fail -> exit 1
	_, _, err = execMatchdayForTest(deps, "--league", "54", "--date", "2026-11-28", "--json")
	assertExitCode(t, err, 1)

	// Partial failure (54 fails, 146 succeeds) -> exit 0 + warning
	jsonOut, errOut, err := execMatchdayForTest(deps, "--league", "54,146", "--date", "2026-11-28", "--json")
	assertExitCode(t, err, 0)
	if !strings.Contains(errOut, "Warning:") {
		t.Errorf("expected stderr Warning on partial failure, got %q", errOut)
	}

	var parsed matchdayJSONOutput
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("unmarshal JSON: %v\n%s", err, jsonOut)
	}
	if parsed.Summary.Total != 5 ||
		parsed.Summary.NotStarted != 1 ||
		parsed.Summary.Live != 1 ||
		parsed.Summary.Finished != 1 ||
		parsed.Summary.Postponed != 1 ||
		parsed.Summary.Cancelled != 1 {
		t.Fatalf("unexpected summary: %+v", parsed.Summary)
	}
	if len(parsed.Warnings) != 1 {
		t.Errorf("warnings len = %d, want 1", len(parsed.Warnings))
	}
	// Check 0 - 0 finished scores are 0 (not null) and not_started scores are null
	if parsed.Matches[0].HomeScore == nil || *parsed.Matches[0].HomeScore != 0 {
		t.Errorf("finished 0-0 match HomeScore = %v, want 0", parsed.Matches[0].HomeScore)
	}
	if parsed.Matches[1].HomeScore != nil || parsed.Matches[1].LiveTime != nil {
		t.Errorf("not_started match should have nil HomeScore and LiveTime, got %v / %v",
			parsed.Matches[1].HomeScore, parsed.Matches[1].LiveTime)
	}
	if parsed.Matches[1].PageURL != "https://www.fotmob.com/matches/pauli-dresden/m1" {
		t.Errorf("PageURL = %q, want full fotmob URL", parsed.Matches[1].PageURL)
	}

	// Plain output formatting and zero ANSI codes
	plainOut, _, err := execMatchdayForTest(deps, "--league", "146", "--date", "2026-11-28", "--plain")
	assertExitCode(t, err, 0)
	if strings.Contains(plainOut, "\x1b") {
		t.Errorf("plain output must not contain ANSI escapes: %q", plainOut)
	}
	for _, substr := range []string{
		"Matchday: 2026-11-28 (2. Bundesliga)",
		"12:00  Hamburger SV 0 - 0 Fortuna Düsseldorf  [2. Bundesliga]  (FT)",
		"13:00  St. Pauli vs Dynamo Dresden  [2. Bundesliga]  (not started)",
		"14:00  Hannover 96 2 - 1 Schalke 04  [2. Bundesliga]  (LIVE 67')",
		"15:00  Hertha BSC vs Karlsruher SC  [2. Bundesliga]  (postponed)",
		"16:00  1. FC Nürnberg vs Greuther Fürth  [2. Bundesliga]  (cancelled)",
	} {
		if !strings.Contains(plainOut, substr) {
			t.Errorf("plain output missing %q\nGot:\n%s", substr, plainOut)
		}
	}
}

func TestMatchday_MockAndZeroDiskMutation(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	deps := defaultMatchdayDeps()
	deps.now = func() time.Time { return time.Date(2026, 11, 28, 10, 0, 0, 0, berlin) }
	deps.location = func() *time.Location { return berlin }

	t.Run("empty HOME creates no config dirs", func(t *testing.T) {
		tmpHome := t.TempDir()
		xdgConfig := filepath.Join(tmpHome, ".config")
		t.Setenv("HOME", tmpHome)
		t.Setenv("XDG_CONFIG_HOME", xdgConfig)

		out, _, runErr := execMatchdayForTest(deps, "--mock", "--team", "FC St. Pauli", "--days", "2", "--json")
		assertExitCode(t, runErr, 0)

		var parsed matchdayJSONOutput
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("unmarshal mock JSON: %v\n%s", err, out)
		}
		if parsed.Summary.Total < 2 || !parsed.Query.Mock {
			t.Fatalf("expected >=2 St. Pauli mock matches across 2 days, got %+v", parsed.Summary)
		}
		if parsed.Warnings == nil {
			t.Error("expected non-nil warnings slice in JSON")
		}

		plainOut, _, runErr := execMatchdayForTest(deps, "--mock", "--team", "St. Pauli", "--plain")
		assertExitCode(t, runErr, 0)
		if !strings.Contains(plainOut, "St. Pauli") {
			t.Errorf("expected St. Pauli in plain mock output, got:\n%s", plainOut)
		}

		for _, p := range []string{
			filepath.Join(tmpHome, ".golazo"),
			filepath.Join(xdgConfig, "golazo"),
		} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("golazo matchday unexpectedly created %s", p)
			}
		}
	})

	t.Run("existing settings.yaml untouched", func(t *testing.T) {
		tmpHome := t.TempDir()
		xdgConfig := filepath.Join(tmpHome, ".config")
		t.Setenv("HOME", tmpHome)
		t.Setenv("XDG_CONFIG_HOME", xdgConfig)

		sentinel := []byte("selected_leagues:\n  - 47\n")
		paths := []string{
			filepath.Join(tmpHome, ".golazo", "settings.yaml"),
			filepath.Join(xdgConfig, "golazo", "settings.yaml"),
		}
		for _, p := range paths {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(p, sentinel, 0o644); err != nil {
				t.Fatalf("write sentinel: %v", err)
			}
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(buildTestLeagueHTML(t, 54, "Bundesliga", "Germany", "GER", nil)))
		}))
		defer srv.Close()

		liveDeps := deps
		liveDeps.newFetcher = func() MatchFetcher {
			return fotmob.NewClientWithOptions(
				fotmob.WithPageBaseURL(srv.URL),
				fotmob.WithRateLimit(0),
				fotmob.WithoutEmptyCache(),
			)
		}

		_, _, runErr := execMatchdayForTest(liveDeps, "--league", "54", "--plain")
		assertExitCode(t, runErr, 0)
		_, _, runErr = execMatchdayForTest(liveDeps, "--league", "54", "--json")
		assertExitCode(t, runErr, 0)
		_, _, runErr = execMatchdayForTest(liveDeps, "--mock", "--json")
		assertExitCode(t, runErr, 0)

		for _, p := range paths {
			gotBytes, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read sentinel %s: %v", p, err)
			}
			if !bytes.Equal(gotBytes, sentinel) {
				t.Errorf("%s modified: got %q, want %q", p, gotBytes, sentinel)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(p), "empty-results.json")); !os.IsNotExist(err) {
				t.Errorf("empty-results.json should not be created in %s", filepath.Dir(p))
			}
		}
	})
}

func TestMatchday_StatusAndTimeoutFlags(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("load Europe/Berlin: %v", err)
	}
	fixedNow := time.Date(2026, 11, 28, 15, 0, 0, 0, berlin)
	deps := matchdayDeps{
		now:      func() time.Time { return fixedNow },
		location: func() *time.Location { return berlin },
		mockData: data.MockMatchdayMatches,
	}

	t.Run("invalid status and timeout return exit 2", func(t *testing.T) {
		for _, args := range [][]string{
			{"--mock", "--status", "bogus"},
			{"--mock", "--status="},
			{"--mock", "--timeout", "500ms"},
			{"--mock", "--timeout", "61s"},
		} {
			_, _, runErr := execMatchdayForTest(deps, args...)
			assertExitCode(t, runErr, 2)
		}
	})

	t.Run("status live filters matches in json", func(t *testing.T) {
		out, _, runErr := execMatchdayForTest(deps, "--mock", "--status", "live", "--json")
		assertExitCode(t, runErr, 0)
		var parsed matchdayJSONOutput
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("unmarshal json: %v", err)
		}
		if len(parsed.Matches) == 0 {
			t.Fatal("expected at least one live mock match")
		}
		for _, m := range parsed.Matches {
			if m.Status != api.MatchStatusLive {
				t.Errorf("expected live match, got %q", m.Status)
			}
		}
		if len(parsed.Query.Statuses) != 1 || parsed.Query.Statuses[0] != api.MatchStatusLive {
			t.Errorf("query.statuses = %v, want [live]", parsed.Query.Statuses)
		}
	})

	t.Run("bidi live_time sanitized via fotmob fetcher", func(t *testing.T) {
		started := true
		notFinished := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			html := buildTestLeagueHTML(t, 146, "2. Bundesliga", "Germany", "GER", []fixtureMatchSpec{
				{
					id:        "777",
					round:     "14",
					homeID:    "8152",
					homeName:  "St. Pauli",
					homeShort: "St. Pauli",
					awayID:    "8480",
					awayName:  "Dynamo Dresden",
					awayShort: "Dresden",
					utcTime:   "2026-11-28T13:30:00Z",
					started:   &started,
					finished:  &notFinished,
					liveTime:  "14\u200e’\u200e",
					scoreStr:  "1 - 0",
				},
			})
			_, _ = w.Write([]byte(html))
		}))
		defer srv.Close()

		liveDeps := deps
		liveDeps.newFetcher = func() MatchFetcher {
			return fotmob.NewClientWithOptions(
				fotmob.WithPageBaseURL(srv.URL),
				fotmob.WithHTTPClient(srv.Client()),
				fotmob.WithRateLimit(0),
				fotmob.WithoutEmptyCache(),
			)
		}

		out, _, runErr := execMatchdayForTest(liveDeps, "--league", "146", "--status", "live", "--timeout", "5s", "--plain")
		assertExitCode(t, runErr, 0)
		if !strings.Contains(out, "(LIVE 14')") || strings.Contains(out, "\u200e") {
			t.Errorf("expected sanitized (LIVE 14'), got: %q", out)
		}
	})
}
