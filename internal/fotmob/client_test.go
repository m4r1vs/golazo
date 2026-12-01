package fotmob

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xjuanma/golazo/internal/api"
	"github.com/0xjuanma/golazo/internal/ratelimit"
)

// newTestClient creates a Client pointing at the given test server URL.
func newTestClient(baseURL string) *Client {
	return &Client{
		httpClient:    &http.Client{Timeout: 5 * time.Second},
		baseURL:       baseURL,
		rateLimiter:   ratelimit.New(0), // no delay in tests
		cache:         NewResponseCache(DefaultCacheConfig()),
		pageURLs:      make(map[int]string, 10),
		maxConcurrent: make(chan struct{}, 10),
	}
}

// minimalMatchDetailsJSON returns a valid fotmobMatchDetails JSON for match 12345.
func minimalMatchDetailsJSON() []byte {
	finished := true
	resp := fotmobMatchDetails{}
	resp.General.MatchID = "12345"
	resp.General.HomeTeam.ID = 1
	resp.General.HomeTeam.Name = "Home FC"
	resp.General.AwayTeam.ID = 2
	resp.General.AwayTeam.Name = "Away FC"
	resp.General.LeagueID = 47
	resp.General.LeagueName = "Premier League"
	resp.General.Round = "10"
	resp.Header.Status.UTCTime = "2026-03-10T20:00:00Z"
	resp.Header.Status.Finished = &finished
	resp.Header.Teams = []struct {
		ID    int    `json:"id"`
		Name  string `json:"name"`
		Score int    `json:"score"`
	}{
		{ID: 1, Name: "Home FC", Score: 2},
		{ID: 2, Name: "Away FC", Score: 1},
	}

	data, _ := json.Marshal(resp)
	return data
}

func TestMatchDetails_ValidResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(minimalMatchDetailsJSON())
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	details, err := client.matchDetailsFromAPI(context.Background(), 12345)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if details == nil {
		t.Fatal("details is nil")
	}
	if details.ID != 12345 {
		t.Errorf("ID = %d, want 12345", details.ID)
	}
	if details.HomeTeam.Name != "Home FC" {
		t.Errorf("HomeTeam.Name = %q, want %q", details.HomeTeam.Name, "Home FC")
	}
	if details.AwayTeam.Name != "Away FC" {
		t.Errorf("AwayTeam.Name = %q, want %q", details.AwayTeam.Name, "Away FC")
	}
	if details.Status != api.MatchStatusFinished {
		t.Errorf("Status = %q, want %q", details.Status, api.MatchStatusFinished)
	}
	if details.HomeScore == nil || *details.HomeScore != 2 {
		t.Errorf("HomeScore = %v, want 2", details.HomeScore)
	}
	if details.AwayScore == nil || *details.AwayScore != 1 {
		t.Errorf("AwayScore = %v, want 1", details.AwayScore)
	}
	if details.Winner == nil || *details.Winner != "home" {
		t.Errorf("Winner = %v, want 'home'", details.Winner)
	}
}

func TestMatchDetails_CacheHit(t *testing.T) {
	var callCount atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write(minimalMatchDetailsJSON())
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	// First call hits the server.
	_, err := client.matchDetailsFromAPI(context.Background(), 12345)
	if err != nil {
		t.Fatalf("first call error: %v", err)
	}
	if callCount.Load() != 1 {
		t.Fatalf("expected 1 server call, got %d", callCount.Load())
	}

	// Second call should be served from cache (matchDetailsFromAPI caches results).
	_, err = client.matchDetailsFromAPI(context.Background(), 12345)
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}

	// The second call goes through matchDetailsFromAPI which also caches,
	// but since it doesn't check cache itself (MatchDetails does), we verify
	// through the MatchDetails method instead.
	// Reset to test the full MatchDetails path with cache.
	callCount.Store(0)
	client2 := newTestClient(server.URL)

	// First call via MatchDetails (no pageURL, so falls through to API).
	details1, err := client2.MatchDetails(context.Background(), 12345)
	if err != nil {
		t.Fatalf("MatchDetails first call error: %v", err)
	}
	if details1 == nil {
		t.Fatal("first call returned nil")
	}
	firstCount := callCount.Load()

	// Second call should hit cache - no additional server call.
	details2, err := client2.MatchDetails(context.Background(), 12345)
	if err != nil {
		t.Fatalf("MatchDetails second call error: %v", err)
	}
	if details2 == nil {
		t.Fatal("second call returned nil")
	}
	if callCount.Load() != firstCount {
		t.Errorf("expected cache hit (server calls %d), but got %d server calls", firstCount, callCount.Load())
	}
}

func TestMatchDetails_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	_, err := client.matchDetailsFromAPI(context.Background(), 99999)
	if err == nil {
		t.Fatal("expected error for 500 response, got nil")
	}
}

func TestMatchDetails_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{invalid json`))
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	_, err := client.matchDetailsFromAPI(context.Background(), 99999)
	if err == nil {
		t.Fatal("expected error for invalid JSON, got nil")
	}
}

func TestMatchDetails_ContextCancelled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.Write(minimalMatchDetailsJSON())
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err := client.matchDetailsFromAPI(ctx, 12345)
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

func TestStoreAndGetPageURL(t *testing.T) {
	client := newTestClient("http://unused")

	client.StorePageURL(123, "/matches/a-vs-b/slug")
	got := client.getPageURL(123)
	if got != "/matches/a-vs-b/slug" {
		t.Errorf("getPageURL(123) = %q, want /matches/a-vs-b/slug", got)
	}

	// Empty URL should not be stored.
	client.StorePageURL(456, "")
	got = client.getPageURL(456)
	if got != "" {
		t.Errorf("getPageURL(456) = %q, want empty (should not store empty)", got)
	}

	// Missing key returns empty.
	got = client.getPageURL(789)
	if got != "" {
		t.Errorf("getPageURL(789) = %q, want empty", got)
	}
}

func TestExtractPageProps(t *testing.T) {
	validHTML := `<html><head><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"general":{"matchId":"123"}}}}</script></head></html>`

	props, err := extractPageProps(validHTML)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(props, &parsed); err != nil {
		t.Fatalf("failed to parse pageProps: %v", err)
	}
	gen, ok := parsed["general"].(map[string]any)
	if !ok {
		t.Fatal("expected general key in pageProps")
	}
	if gen["matchId"] != "123" {
		t.Errorf("matchId = %v, want 123", gen["matchId"])
	}
}

func TestExtractPageProps_MissingMarker(t *testing.T) {
	_, err := extractPageProps("<html><body>no next data</body></html>")
	if err == nil {
		t.Fatal("expected error for missing __NEXT_DATA__, got nil")
	}
}

func TestResponseCache_MatchDetails(t *testing.T) {
	cache := NewResponseCache(DefaultCacheConfig())

	// Miss
	if got := cache.Details(1); got != nil {
		t.Error("expected nil for cache miss")
	}

	// Set and hit
	details := &api.MatchDetails{}
	details.ID = 1
	details.Status = api.MatchStatusLive
	cache.SetDetails(1, details)

	got := cache.Details(1)
	if got == nil {
		t.Fatal("expected cache hit")
	}
	if got.ID != 1 {
		t.Errorf("cached ID = %d, want 1", got.ID)
	}

	// Clear and miss
	cache.ClearMatchDetails(1)
	if got := cache.Details(1); got != nil {
		t.Error("expected nil after clear")
	}
}

func TestResponseCache_Matches(t *testing.T) {
	cache := NewResponseCache(DefaultCacheConfig())

	// Miss
	if got := cache.Matches("2026-03-10"); got != nil {
		t.Error("expected nil for cache miss")
	}

	// Set and hit
	matches := []api.Match{{ID: 1}, {ID: 2}}
	cache.SetMatches("2026-03-10", matches)

	got := cache.Matches("2026-03-10")
	if got == nil {
		t.Fatal("expected cache hit")
	}
	if len(got) != 2 {
		t.Errorf("cached matches len = %d, want 2", len(got))
	}
}

func buildLeaguePageHTML(t *testing.T, leagueID int, name, country, code string, matches []fotmobMatch) string {
	t.Helper()
	payload := map[string]any{
		"props": map[string]any{
			"pageProps": map[string]any{
				"details": map[string]any{
					"id":          leagueID,
					"name":        name,
					"country":     country,
					"countryCode": code,
				},
				"fixtures": map[string]any{
					"allMatches": matches,
				},
			},
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal league payload: %v", err)
	}
	return fmt.Sprintf(`<!doctype html><html><head><script id="__NEXT_DATA__" type="application/json">%s</script></head><body></body></html>`, string(b))
}

func TestLeagueMatches_ValidHTMLAndStatuses(t *testing.T) {
	started := true
	finished := true
	cancelled := true
	notStarted := false

	fixtures := []fotmobMatch{
		{
			ID:      "5881742",
			Round:   "13",
			Home:    team{ID: "8480", Name: "Dynamo Dresden", ShortName: "Dresden"},
			Away:    team{ID: "8152", Name: "St. Pauli", ShortName: "St. Pauli"},
			Status:  status{UTCTime: "2026-11-28T12:00:00Z", Started: &notStarted, Finished: &notStarted, Cancelled: &notStarted},
			PageURL: "/matches/st-pauli-vs-dynamo-dresden/2acuyk#5881742",
		},
		{
			ID:      "5881743",
			Round:   "13",
			Home:    team{ID: "9904", Name: "Hannover 96", ShortName: "Hannover"},
			Away:    team{ID: "10189", Name: "Schalke 04", ShortName: "Schalke"},
			Status:  status{UTCTime: "2026-11-28T17:30:00Z", Started: &started, Finished: &notStarted, LiveTime: &liveTime{Short: "63'"}, ScoreStr: "2 - 1"},
			PageURL: "/matches/hannover-vs-schalke/abc123#5881743",
		},
		{
			ID:      "5881744",
			Round:   "12",
			Home:    team{ID: "9790", Name: "Hamburger SV", ShortName: "HSV"},
			Away:    team{ID: "8194", Name: "Fortuna Düsseldorf", ShortName: "Düsseldorf"},
			Status:  status{UTCTime: "2026-11-27T17:30:00Z", Started: &started, Finished: &finished, ScoreStr: "1 - 1"},
			PageURL: "/matches/hsv-vs-fortuna/def456#5881744",
		},
		{
			ID:      "5881745",
			Round:   "13",
			Home:    team{ID: "8177", Name: "Hertha BSC", ShortName: "Hertha"},
			Away:    team{ID: "8295", Name: "Karlsruher SC", ShortName: "Karlsruhe"},
			Status:  status{UTCTime: "2026-11-29T12:30:00Z", Cancelled: &cancelled, Reason: &statusReason{Short: "PP", ShortKey: "postponed", Long: "Postponed", LongKey: "postponed"}},
			PageURL: "/matches/hertha-vs-ksc/ghi789#5881745",
		},
		{
			ID:      "5881746",
			Round:   "13",
			Home:    team{ID: "8180", Name: "1. FC Nürnberg", ShortName: "Nürnberg"},
			Away:    team{ID: "8181", Name: "Greuther Fürth", ShortName: "Fürth"},
			Status:  status{UTCTime: "2026-11-29T12:30:00Z", Cancelled: &cancelled},
			PageURL: "/matches/fcn-vs-fuerth/jkl012#5881746",
		},
	}

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/leagues/146" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(buildLeaguePageHTML(t, 146, "2. Bundesliga", "Germany", "GER", fixtures)))
	}))
	defer srv.Close()

	client := NewClientWithOptions(
		WithPageBaseURL(srv.URL),
		WithHTTPClient(srv.Client()),
		WithRateLimit(0),
		WithoutEmptyCache(),
	)

	got, err := client.LeagueMatches(context.Background(), 146)
	if err != nil {
		t.Fatalf("LeagueMatches error: %v", err)
	}
	if calls.Load() != 1 {
		t.Errorf("HTTP calls = %d, want 1", calls.Load())
	}
	if len(got) != 5 {
		t.Fatalf("len(matches) = %d, want 5 (including postponed and cancelled)", len(got))
	}

	// Verify League backfill from details
	for i, m := range got {
		if m.League.ID != 146 || m.League.Name != "2. Bundesliga" || m.League.Country != "Germany" || m.League.CountryCode != "GER" {
			t.Errorf("match[%d].League = %+v, want 2. Bundesliga (146, Germany, GER)", i, m.League)
		}
	}

	// Verify PageURL fragment stripping and StorePageURL
	if got[0].PageURL != "/matches/st-pauli-vs-dynamo-dresden/2acuyk" {
		t.Errorf("got[0].PageURL = %q, want stripped slug", got[0].PageURL)
	}
	if stored := client.getPageURL(5881742); stored != "/matches/st-pauli-vs-dynamo-dresden/2acuyk" {
		t.Errorf("stored pageURL = %q, want stripped slug", stored)
	}

	// Verify all 5 statuses & scoreStr parsing
	wantStatuses := []api.MatchStatus{
		api.MatchStatusNotStarted,
		api.MatchStatusLive,
		api.MatchStatusFinished,
		api.MatchStatusPostponed,
		api.MatchStatusCancelled,
	}
	for i, want := range wantStatuses {
		if got[i].Status != want {
			t.Errorf("got[%d].Status = %q, want %q", i, got[i].Status, want)
		}
	}
	if got[1].LiveTime == nil || *got[1].LiveTime != "63'" {
		t.Errorf("live match LiveTime = %v, want 63'", got[1].LiveTime)
	}
	if got[2].HomeScore == nil || *got[2].HomeScore != 1 || got[2].AwayScore == nil || *got[2].AwayScore != 1 {
		t.Errorf("finished score = (%v, %v), want (1, 1)", got[2].HomeScore, got[2].AwayScore)
	}
}

func TestLeagueMatches_Errors(t *testing.T) {
	t.Run("http 500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithRateLimit(0), WithoutEmptyCache())
		if _, err := c.LeagueMatches(context.Background(), 54); err == nil {
			t.Fatal("expected error on 500 status")
		}
	})

	t.Run("missing NEXT_DATA", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html><body>plain html</body></html>"))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithRateLimit(0), WithoutEmptyCache())
		if _, err := c.LeagueMatches(context.Background(), 54); err == nil {
			t.Fatal("expected error when __NEXT_DATA__ is missing")
		}
	})

	t.Run("malformed pageProps json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html><script id="__NEXT_DATA__">{"props":{"pageProps":{"fixtures":"not-an-object"}}}</script></html>`))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithRateLimit(0), WithoutEmptyCache())
		if _, err := c.LeagueMatches(context.Background(), 54); err == nil {
			t.Fatal("expected error on malformed pageProps JSON")
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(buildLeaguePageHTML(t, 54, "Bundesliga", "Germany", "GER", nil)))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithRateLimit(time.Second), WithoutEmptyCache())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := c.LeagueMatches(ctx, 54); err == nil {
			t.Fatal("expected error for cancelled context")
		}
	})
}

func TestNewClientWithOptions_WithoutEmptyCacheNoConfigDir(t *testing.T) {
	tmpHome := t.TempDir()
	xdgConfig := filepath.Join(tmpHome, ".config")
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(buildLeaguePageHTML(t, 54, "Bundesliga", "Germany", "GER", nil)))
	}))
	defer srv.Close()

	client := NewClientWithOptions(
		WithPageBaseURL(srv.URL),
		WithRateLimit(0),
		WithoutEmptyCache(),
	)

	if _, err := client.LeagueMatches(context.Background(), 54); err != nil {
		t.Fatalf("LeagueMatches error: %v", err)
	}
	if err := client.SaveEmptyCache(); err != nil {
		t.Fatalf("SaveEmptyCache error: %v", err)
	}

	for _, p := range []string{
		filepath.Join(tmpHome, ".golazo"),
		filepath.Join(xdgConfig, "golazo"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("expected %s not to exist when WithoutEmptyCache is used", p)
		}
	}
}

func TestLeagueTable_ValidHTMLAndContextCancel(t *testing.T) {
	buildTableHTML := func(tablePayload any) string {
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

	t.Run("regular league table", func(t *testing.T) {
		rows := []map[string]any{
			{
				"id":          8152,
				"name":        "St. Pauli",
				"shortName":   "St. Pauli",
				"idx":         11,
				"played":      13,
				"wins":        3,
				"draws":       6,
				"losses":      4,
				"scoresStr":   "16-18",
				"goalConDiff": -2,
				"pts":         15,
			},
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(buildTableHTML([]map[string]any{
				{
					"data": map[string]any{
						"table": map[string]any{
							"all": rows,
						},
					},
				},
			})))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRateLimit(0), WithoutEmptyCache())
		entries, err := c.LeagueTable(context.Background(), 146, "2. Bundesliga")
		if err != nil {
			t.Fatalf("LeagueTable error: %v", err)
		}
		if len(entries) != 1 || entries[0].Team.ID != 8152 || entries[0].Position != 11 || entries[0].Points != 15 {
			t.Fatalf("unexpected entries: %+v", entries)
		}
	})

	t.Run("multi-table format", func(t *testing.T) {
		rows := []map[string]any{
			{
				"id":          9823,
				"name":        "Bayern München",
				"shortName":   "Bayern",
				"idx":         1,
				"played":      12,
				"wins":        10,
				"draws":       2,
				"losses":      0,
				"scoresStr":   "35-10",
				"goalConDiff": 25,
				"pts":         32,
			},
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(buildTableHTML([]map[string]any{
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
			})))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRateLimit(0), WithoutEmptyCache())
		entries, err := c.LeagueTable(context.Background(), 42, "UEFA Champions League")
		if err != nil {
			t.Fatalf("LeagueTable multi-table error: %v", err)
		}
		if len(entries) != 1 || entries[0].Team.ID != 9823 {
			t.Fatalf("unexpected multi-table entries: %+v", entries)
		}
	})

	t.Run("missing table data", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(buildTableHTML([]map[string]any{})))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRateLimit(0), WithoutEmptyCache())
		if _, err := c.LeagueTable(context.Background(), 209, "DFB Pokal"); err == nil {
			t.Fatal("expected error when table data is missing")
		}
	})

	t.Run("cancelled context during rate limit", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(buildTableHTML([]map[string]any{})))
		}))
		defer srv.Close()

		c := NewClientWithOptions(WithPageBaseURL(srv.URL), WithRateLimit(time.Second), WithoutEmptyCache())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := c.LeagueTable(ctx, 54, "Bundesliga"); err == nil {
			t.Fatal("expected error for cancelled context")
		}
	})
}
