package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/0xjuanma/golazo/internal/api"
	"github.com/0xjuanma/golazo/internal/data"
	"github.com/0xjuanma/golazo/internal/fotmob"
	"github.com/spf13/cobra"
)

const (
	maxMatchdayDays      = 31
	matchdayFetchTimeout = 20 * time.Second
	fotmobWebBaseURL     = "https://www.fotmob.com"
)

var defaultMatchdayLeagues = []string{"54", "146", "209"}

// MatchFetcher fetches all matches for a given league ID.
type MatchFetcher interface {
	LeagueMatches(ctx context.Context, leagueID int) ([]api.Match, error)
}

type matchdayOptions struct {
	team     string
	leagues  []string
	statuses []string
	date     string
	days     int
	timeout  time.Duration
	jsonOut  bool
	plainOut bool
	mock     bool
}

type matchdayDeps struct {
	now        func() time.Time
	location   func() *time.Location
	newFetcher func() MatchFetcher
	mockData   func(time.Time) []api.Match
}

func defaultMatchdayDeps() matchdayDeps {
	return matchdayDeps{
		now:      time.Now,
		location: func() *time.Location { return time.Local },
		newFetcher: func() MatchFetcher {
			return fotmob.NewClientWithOptions(fotmob.WithoutEmptyCache())
		},
		mockData: data.MockMatchdayMatches,
	}
}

func newMatchdayCmd() *cobra.Command {
	return newMatchdayCmdWithDeps(defaultMatchdayDeps())
}

func newMatchdayCmdWithDeps(deps matchdayDeps) *cobra.Command {
	opts := &matchdayOptions{}

	cmd := &cobra.Command{
		Use:           "matchday",
		Short:         "Show football matchday schedules and results without launching the TUI",
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &exitError{
					code: 2,
					err:  fmt.Errorf("unexpected positional argument(s): %s", strings.Join(args, " ")),
				}
			}
			return nil
		},
		Example: strings.Join([]string{
			"  golazo matchday",
			"  golazo matchday --team \"St. Pauli\" --days 3",
			"  golazo matchday --league 54,146,209 --date tomorrow --json",
			"  golazo matchday --league bundesliga --date 2026-11-28 --days 2 --plain",
		}, "\n"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatchday(cmd, opts, deps)
		},
	}

	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return &exitError{code: 2, err: err}
	})

	cmd.Flags().StringVar(&opts.team, "team", "", "Filter matches by team name or ID (e.g. \"St. Pauli\", \"8152\")")
	cmd.Flags().StringSliceVarP(&opts.leagues, "league", "l", append([]string(nil), defaultMatchdayLeagues...), "League ID(s) or name(s), repeatable or comma-separated")
	cmd.Flags().StringSliceVar(&opts.statuses, "status", nil, "Filter matches by status (not_started, live, finished, postponed, cancelled)")
	cmd.Flags().StringVarP(&opts.date, "date", "d", "today", "Start date in local time: today, tomorrow, yesterday, or YYYY-MM-DD")
	cmd.Flags().IntVarP(&opts.days, "days", "n", 1, "Number of consecutive local calendar days to include (1..31)")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", matchdayFetchTimeout, "HTTP fetch timeout (1s..60s)")
	cmd.Flags().BoolVar(&opts.jsonOut, "json", false, "Output structured JSON")
	cmd.Flags().BoolVar(&opts.plainOut, "plain", false, "Output plain text (default)")
	cmd.Flags().BoolVar(&opts.mock, "mock", false, "Use deterministic in-memory mock fixtures without network or disk access")

	return cmd
}

func runMatchday(cmd *cobra.Command, opts *matchdayOptions, deps matchdayDeps) error {
	if opts.jsonOut && opts.plainOut {
		return &exitError{code: 2, err: fmt.Errorf("--json and --plain are mutually exclusive")}
	}
	if opts.days < 1 || opts.days > maxMatchdayDays {
		return &exitError{code: 2, err: fmt.Errorf("--days must be between 1 and %d (got %d)", maxMatchdayDays, opts.days)}
	}
	if opts.timeout < time.Second || opts.timeout > 60*time.Second {
		return &exitError{code: 2, err: fmt.Errorf("--timeout must be between 1s and 60s (got %s)", opts.timeout)}
	}
	if cmd.Flags().Changed("league") && len(opts.leagues) == 0 {
		return &exitError{code: 2, err: fmt.Errorf("--league cannot be empty")}
	}
	resolvedStatuses, err := resolveStatuses(opts.statuses, cmd.Flags().Changed("status"))
	if err != nil {
		return &exitError{code: 2, err: err}
	}

	resolvedLeagues, err := resolveLeagues(opts.leagues)
	if err != nil {
		return &exitError{code: 2, err: err}
	}

	nowFn := deps.now
	if nowFn == nil {
		nowFn = time.Now
	}
	locFn := deps.location
	if locFn == nil {
		locFn = func() *time.Location { return time.Local }
	}
	loc := locFn()
	if loc == nil {
		loc = time.Local
	}
	now := nowFn().In(loc)

	startDay, err := parseMatchdayDate(opts.date, now, loc)
	if err != nil {
		return &exitError{code: 2, err: err}
	}
	endDay := startDay.AddDate(0, 0, opts.days)

	// Validation succeeded: runtime errors should not dump CLI usage help.
	cmd.SilenceUsage = true

	var rawMatches []api.Match
	warnings := make([]string, 0)

	if opts.mock {
		mockFn := deps.mockData
		if mockFn == nil {
			mockFn = data.MockMatchdayMatches
		}
		leagueSet := make(map[int]struct{}, len(resolvedLeagues))
		for _, lg := range resolvedLeagues {
			leagueSet[lg.ID] = struct{}{}
		}
		for _, m := range mockFn(now) {
			if _, ok := leagueSet[m.League.ID]; ok {
				rawMatches = append(rawMatches, m)
			}
		}
	} else {
		newFetcher := deps.newFetcher
		if newFetcher == nil {
			newFetcher = defaultMatchdayDeps().newFetcher
		}
		fetcher := newFetcher()

		fetchCtx, cancel := context.WithTimeout(cmd.Context(), opts.timeout)
		defer cancel()

		type leagueFetchResult struct {
			matches []api.Match
			err     error
		}
		results := make([]leagueFetchResult, len(resolvedLeagues))

		var wg sync.WaitGroup
		for i, lg := range resolvedLeagues {
			wg.Add(1)
			go func(idx int, info data.LeagueInfo) {
				defer wg.Done()
				ms, fetchErr := fetcher.LeagueMatches(fetchCtx, info.ID)
				if fetchErr == nil {
					for j := range ms {
						if ms[j].League.ID == 0 {
							ms[j].League.ID = info.ID
						}
						if ms[j].League.Name == "" {
							ms[j].League.Name = info.Name
						}
						if ms[j].League.Country == "" {
							ms[j].League.Country = info.Country
						}
					}
				}
				results[idx] = leagueFetchResult{matches: ms, err: fetchErr}
			}(i, lg)
		}
		wg.Wait()

		successCount := 0
		for i, res := range results {
			if res.err != nil {
				warnings = append(warnings, fmt.Sprintf("league %d (%s): %v", resolvedLeagues[i].ID, resolvedLeagues[i].Name, res.err))
				continue
			}
			successCount++
			rawMatches = append(rawMatches, res.matches...)
		}

		if successCount == 0 {
			return &exitError{
				code: 1,
				err:  fmt.Errorf("failed to fetch matchday data: %s", strings.Join(warnings, "; ")),
			}
		}
	}

	filtered := filterAndSortMatches(rawMatches, startDay, endDay, loc, opts.team, resolvedStatuses)

	for _, w := range warnings {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}

	if opts.jsonOut {
		return writeMatchdayJSON(cmd.OutOrStdout(), opts, startDay, loc, resolvedLeagues, resolvedStatuses, filtered, warnings)
	}
	return writeMatchdayPlain(cmd.OutOrStdout(), opts, startDay, loc, resolvedLeagues, filtered)
}

func resolveStatuses(raw []string, changed bool) ([]api.MatchStatus, error) {
	if !changed {
		return nil, nil
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("--status cannot be empty")
	}
	out := make([]api.MatchStatus, 0, len(raw))
	seen := make(map[api.MatchStatus]bool, len(raw))
	for _, tok := range raw {
		norm := api.MatchStatus(strings.ToLower(strings.TrimSpace(tok)))
		switch norm {
		case api.MatchStatusNotStarted, api.MatchStatusLive, api.MatchStatusFinished, api.MatchStatusPostponed, api.MatchStatusCancelled:
			if !seen[norm] {
				seen[norm] = true
				out = append(out, norm)
			}
		default:
			return nil, fmt.Errorf("invalid --status %q (expected not_started, live, finished, postponed, or cancelled)", tok)
		}
	}
	return out, nil
}

func parseMatchdayDate(raw string, now time.Time, loc *time.Location) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("invalid --date %q: expected today, tomorrow, yesterday, or YYYY-MM-DD", raw)
	}

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch strings.ToLower(s) {
	case "today":
		return today, nil
	case "tomorrow":
		return today.AddDate(0, 0, 1), nil
	case "yesterday":
		return today.AddDate(0, 0, -1), nil
	default:
		if len(s) != 10 {
			return time.Time{}, fmt.Errorf("invalid --date %q: expected today, tomorrow, yesterday, or YYYY-MM-DD", raw)
		}
		parsed, err := time.ParseInLocation("2006-01-02", s, loc)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid --date %q: expected today, tomorrow, yesterday, or YYYY-MM-DD", raw)
		}
		return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, loc), nil
	}
}

var canonicalLeagueAliases = map[string]int{
	"bundesliga":             54,
	"1 bundesliga":           54,
	"buli":                   54,
	"2 bundesliga":           146,
	"2te bundesliga":         146,
	"zweite bundesliga":      146,
	"3 liga":                 208,
	"dritte liga":            208,
	"regionalliga":           512,
	"dfb pokal":              209,
	"pokal":                  209,
	"frauen bundesliga":      9676,
	"ucl":                    42,
	"champions league":       42,
	"uefa champions league":  42,
	"uel":                    73,
	"europa league":          73,
	"uefa europa league":     73,
	"uecl":                   10216,
	"conference league":      10216,
	"uefa conference league": 10216,
	"epl":                    47,
	"premier league":         47,
	"laliga":                 87,
	"la liga":                87,
	"serie a":                55,
	"ligue 1":                53,
}

func resolveLeagues(tokens []string) ([]data.LeagueInfo, error) {
	if len(tokens) == 0 {
		return nil, fmt.Errorf("at least one league is required")
	}

	byID := make(map[int]data.LeagueInfo)
	byName := make(map[string]data.LeagueInfo)
	for _, region := range data.GetAllRegions() {
		for _, info := range data.GetLeaguesForRegion(region) {
			if _, exists := byID[info.ID]; !exists {
				byID[info.ID] = info
			}
			norm := normalizeLeagueKey(info.Name)
			if _, exists := byName[norm]; !exists {
				byName[norm] = info
			}
		}
	}

	resolved := make([]data.LeagueInfo, 0, len(tokens))
	seen := make(map[int]bool, len(tokens))

	for _, rawTok := range tokens {
		tok := strings.TrimSpace(rawTok)
		if tok == "" {
			return nil, fmt.Errorf("empty league token in --league")
		}

		var info data.LeagueInfo
		var ok bool

		if isNumericToken(tok) {
			id, err := strconv.Atoi(tok)
			if err != nil {
				return nil, fmt.Errorf("invalid league ID %q", tok)
			}
			info, ok = byID[id]
			if !ok {
				return nil, fmt.Errorf("unknown league ID %q", tok)
			}
		} else {
			norm := normalizeLeagueKey(tok)
			if aliasID, isAlias := canonicalLeagueAliases[norm]; isAlias {
				info, ok = byID[aliasID]
			}
			if !ok {
				info, ok = byName[norm]
			}
			if !ok {
				return nil, fmt.Errorf("unknown league %q", tok)
			}
		}

		if !seen[info.ID] {
			seen[info.ID] = true
			resolved = append(resolved, info)
		}
	}

	return resolved, nil
}

func isNumericToken(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 && (r == '-' || r == '+') {
			if len(s) == 1 {
				return false
			}
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func normalizeLeagueKey(s string) string {
	folded := foldDiacritics(strings.ToLower(strings.TrimSpace(s)))
	replacer := strings.NewReplacer(".", " ", "-", " ", "_", " ", "/", " ")
	return strings.Join(strings.Fields(replacer.Replace(folded)), " ")
}

var clubPrefixTokens = map[string]bool{
	"fc":    true,
	"cf":    true,
	"sc":    true,
	"sv":    true,
	"tsv":   true,
	"vfb":   true,
	"vfl":   true,
	"tsg":   true,
	"fsv":   true,
	"bsg":   true,
	"rb":    true,
	"bv":    true,
	"bvb":   true,
	"bsc":   true,
	"spvgg": true,
	"sg":    true,
	"ssv":   true,
	"tus":   true,
	"afc":   true,
	"rc":    true,
	"ac":    true,
	"as":    true,
	"us":    true,
	"ss":    true,
	"sd":    true,
	"cd":    true,
	"ca":    true,
	"1":     true,
}

func matchTeamQuery(team api.Team, query string) bool {
	q := strings.TrimSpace(query)
	if q == "" {
		return true
	}

	if isNumericToken(q) {
		if id, err := strconv.Atoi(q); err == nil && id > 0 && team.ID == id {
			return true
		}
	}

	qRaw := tokenizeTeamName(q)
	if len(qRaw) == 0 {
		return true
	}
	qStripped := stripClubPrefixes(qRaw)

	candidates := []string{team.Name, team.ShortName}
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		tRaw := tokenizeTeamName(candidate)
		if containsTokenSequence(tRaw, qRaw) {
			return true
		}
		tStripped := stripClubPrefixes(tRaw)
		if containsTokenSequence(tStripped, qStripped) {
			return true
		}
	}
	return false
}

func tokenizeTeamName(s string) []string {
	folded := foldDiacritics(strings.ToLower(s))
	var b strings.Builder
	b.Grow(len(folded))
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

func stripClubPrefixes(tokens []string) []string {
	out := tokens
	for len(out) > 1 && clubPrefixTokens[out[0]] {
		out = out[1:]
	}
	return out
}

func containsTokenSequence(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		match := true
		for j := 0; j < len(needle); j++ {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func foldDiacritics(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'ä', 'Ä', 'á', 'Á', 'à', 'À', 'â', 'Â', 'ã', 'Ã', 'å', 'Å':
			b.WriteByte('a')
		case 'ö', 'Ö', 'ó', 'Ó', 'ò', 'Ò', 'ô', 'Ô', 'õ', 'Õ', 'ø', 'Ø':
			b.WriteByte('o')
		case 'ü', 'Ü', 'ú', 'Ú', 'ù', 'Ù', 'û', 'Û':
			b.WriteByte('u')
		case 'ß':
			b.WriteString("ss")
		case 'é', 'É', 'è', 'È', 'ê', 'Ê', 'ë', 'Ë':
			b.WriteByte('e')
		case 'í', 'Í', 'ì', 'Ì', 'î', 'Î', 'ï', 'Ï', 'ı':
			b.WriteByte('i')
		case 'ñ', 'Ñ', 'ň', 'Ň', 'ń', 'Ń':
			b.WriteByte('n')
		case 'ç', 'Ç', 'č', 'Č', 'ć', 'Ć':
			b.WriteByte('c')
		case 'š', 'Š', 'ś', 'Ś', 'ş', 'Ş':
			b.WriteByte('s')
		case 'ž', 'Ž', 'ź', 'Ź', 'ż', 'Ż':
			b.WriteByte('z')
		case 'ł', 'Ł':
			b.WriteByte('l')
		case 'đ', 'Đ', 'ď', 'Ď':
			b.WriteByte('d')
		case 'ý', 'Ý', 'ÿ', 'Ÿ':
			b.WriteByte('y')
		case 'ř', 'Ř':
			b.WriteByte('r')
		case 'ť', 'Ť':
			b.WriteByte('t')
		case 'ğ', 'Ğ':
			b.WriteByte('g')
		case 'æ', 'Æ':
			b.WriteString("ae")
		case 'œ', 'Œ':
			b.WriteString("oe")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func filterAndSortMatches(matches []api.Match, startDay, endDay time.Time, loc *time.Location, teamQuery string, statuses []api.MatchStatus) []api.Match {
	filtered := make([]api.Match, 0, len(matches))
	seenIDs := make(map[int]bool, len(matches))
	var statusSet map[api.MatchStatus]bool
	if len(statuses) > 0 {
		statusSet = make(map[api.MatchStatus]bool, len(statuses))
		for _, st := range statuses {
			statusSet[st] = true
		}
	}

	for _, m := range matches {
		if m.MatchTime == nil {
			continue
		}
		if statusSet != nil && !statusSet[m.Status] {
			continue
		}
		localTime := m.MatchTime.In(loc)
		if localTime.Before(startDay) || !localTime.Before(endDay) {
			continue
		}
		if !matchTeamQuery(m.HomeTeam, teamQuery) && !matchTeamQuery(m.AwayTeam, teamQuery) {
			continue
		}
		if m.ID != 0 {
			if seenIDs[m.ID] {
				continue
			}
			seenIDs[m.ID] = true
		}
		filtered = append(filtered, m)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		ti, tj := filtered[i].MatchTime, filtered[j].MatchTime
		if !ti.Equal(*tj) {
			return ti.Before(*tj)
		}
		if filtered[i].League.ID != filtered[j].League.ID {
			return filtered[i].League.ID < filtered[j].League.ID
		}
		return filtered[i].ID < filtered[j].ID
	})

	return filtered
}

type matchdayJSONOutput struct {
	Query    matchdayQueryJSON   `json:"query"`
	Summary  matchdaySummaryJSON `json:"summary"`
	Matches  []matchdayMatchJSON `json:"matches"`
	Warnings []string            `json:"warnings"`
}

type matchdayQueryJSON struct {
	StartDate string                  `json:"start_date"`
	EndDate   string                  `json:"end_date"`
	Days      int                     `json:"days"`
	Timezone  string                  `json:"timezone"`
	Leagues   []matchdayLeagueRefJSON `json:"leagues"`
	Team      string                  `json:"team"`
	Statuses  []api.MatchStatus       `json:"statuses,omitempty"`
	Mock      bool                    `json:"mock"`
}

type matchdayLeagueRefJSON struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Country string `json:"country"`
}

type matchdaySummaryJSON struct {
	Total      int `json:"total"`
	NotStarted int `json:"not_started"`
	Live       int `json:"live"`
	Finished   int `json:"finished"`
	Postponed  int `json:"postponed"`
	Cancelled  int `json:"cancelled"`
}

type matchdayMatchJSON struct {
	ID           int                `json:"id"`
	League       matchdayLeagueJSON `json:"league"`
	HomeTeam     matchdayTeamJSON   `json:"home_team"`
	AwayTeam     matchdayTeamJSON   `json:"away_team"`
	Status       api.MatchStatus    `json:"status"`
	HomeScore    *int               `json:"home_score"`
	AwayScore    *int               `json:"away_score"`
	KickoffUTC   string             `json:"kickoff_utc"`
	KickoffLocal string             `json:"kickoff_local"`
	KickoffDate  string             `json:"kickoff_date"`
	KickoffTime  string             `json:"kickoff_time"`
	LiveTime     *string            `json:"live_time"`
	Round        string             `json:"round"`
	PageURL      string             `json:"page_url,omitempty"`
}

type matchdayLeagueJSON struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
}

type matchdayTeamJSON struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
}

func writeMatchdayJSON(
	w io.Writer,
	opts *matchdayOptions,
	startDay time.Time,
	loc *time.Location,
	leagues []data.LeagueInfo,
	statuses []api.MatchStatus,
	matches []api.Match,
	warnings []string,
) error {
	tzName := startDay.Format("MST")
	if tzName == "" {
		tzName = loc.String()
	}

	leagueRefs := make([]matchdayLeagueRefJSON, 0, len(leagues))
	for _, lg := range leagues {
		leagueRefs = append(leagueRefs, matchdayLeagueRefJSON{
			ID:      lg.ID,
			Name:    lg.Name,
			Country: lg.Country,
		})
	}

	summary := matchdaySummaryJSON{Total: len(matches)}
	matchItems := make([]matchdayMatchJSON, 0, len(matches))

	for _, m := range matches {
		switch m.Status {
		case api.MatchStatusNotStarted:
			summary.NotStarted++
		case api.MatchStatusLive:
			summary.Live++
		case api.MatchStatusFinished:
			summary.Finished++
		case api.MatchStatusPostponed:
			summary.Postponed++
		case api.MatchStatusCancelled:
			summary.Cancelled++
		}

		localTime := m.MatchTime.In(loc)
		pageURL := m.PageURL
		if strings.HasPrefix(pageURL, "/") {
			pageURL = fotmobWebBaseURL + pageURL
		}

		matchItems = append(matchItems, matchdayMatchJSON{
			ID: m.ID,
			League: matchdayLeagueJSON{
				ID:          m.League.ID,
				Name:        m.League.Name,
				Country:     m.League.Country,
				CountryCode: m.League.CountryCode,
			},
			HomeTeam: matchdayTeamJSON{
				ID:        m.HomeTeam.ID,
				Name:      m.HomeTeam.Name,
				ShortName: m.HomeTeam.ShortName,
			},
			AwayTeam: matchdayTeamJSON{
				ID:        m.AwayTeam.ID,
				Name:      m.AwayTeam.Name,
				ShortName: m.AwayTeam.ShortName,
			},
			Status:       m.Status,
			HomeScore:    m.HomeScore,
			AwayScore:    m.AwayScore,
			KickoffUTC:   m.MatchTime.UTC().Format(time.RFC3339),
			KickoffLocal: localTime.Format(time.RFC3339),
			KickoffDate:  localTime.Format("2006-01-02"),
			KickoffTime:  localTime.Format("15:04"),
			LiveTime:     m.LiveTime,
			Round:        m.Round,
			PageURL:      pageURL,
		})
	}

	if warnings == nil {
		warnings = []string{}
	}

	payload := matchdayJSONOutput{
		Query: matchdayQueryJSON{
			StartDate: startDay.Format("2006-01-02"),
			EndDate:   startDay.AddDate(0, 0, opts.days-1).Format("2006-01-02"),
			Days:      opts.days,
			Timezone:  tzName,
			Leagues:   leagueRefs,
			Team:      strings.TrimSpace(opts.team),
			Statuses:  statuses,
			Mock:      opts.mock,
		},
		Summary:  summary,
		Matches:  matchItems,
		Warnings: warnings,
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

func writeMatchdayPlain(
	w io.Writer,
	opts *matchdayOptions,
	startDay time.Time,
	loc *time.Location,
	leagues []data.LeagueInfo,
	matches []api.Match,
) error {
	leagueNames := make([]string, 0, len(leagues))
	for _, lg := range leagues {
		leagueNames = append(leagueNames, lg.Name)
	}

	meta := strings.Join(leagueNames, ", ")
	if team := strings.TrimSpace(opts.team); team != "" {
		meta = fmt.Sprintf("%s, team: %q", meta, team)
	}

	startStr := startDay.Format("2006-01-02")
	if opts.days == 1 {
		if _, err := fmt.Fprintf(w, "Matchday: %s (%s)\n", startStr, meta); err != nil {
			return err
		}
	} else {
		endStr := startDay.AddDate(0, 0, opts.days-1).Format("2006-01-02")
		if _, err := fmt.Fprintf(w, "Matchday: %s to %s (%s)\n", startStr, endStr, meta); err != nil {
			return err
		}
	}

	if len(matches) == 0 {
		if team := strings.TrimSpace(opts.team); team != "" {
			_, err := fmt.Fprintf(w, "No matches found for %q.\n", team)
			return err
		}
		_, err := fmt.Fprintln(w, "No matches scheduled.")
		return err
	}

	for _, m := range matches {
		localTime := m.MatchTime.In(loc)
		ts := localTime.Format("15:04")
		if opts.days > 1 {
			ts = localTime.Format("2006-01-02 15:04")
		}

		home := displayTeamName(m.HomeTeam)
		away := displayTeamName(m.AwayTeam)
		matchup := fmt.Sprintf("%s vs %s", home, away)
		if m.HomeScore != nil && m.AwayScore != nil {
			matchup = fmt.Sprintf("%s %d - %d %s", home, *m.HomeScore, *m.AwayScore, away)
		}

		statusTag := formatPlainStatus(m.Status, m.LiveTime)
		leagueLabel := m.League.Name
		if leagueLabel == "" {
			leagueLabel = fmt.Sprintf("League %d", m.League.ID)
		}

		if _, err := fmt.Fprintf(w, "%s  %s  [%s]  %s\n", ts, matchup, leagueLabel, statusTag); err != nil {
			return err
		}
	}

	return nil
}

func displayTeamName(t api.Team) string {
	if strings.TrimSpace(t.Name) != "" {
		return t.Name
	}
	if strings.TrimSpace(t.ShortName) != "" {
		return t.ShortName
	}
	return fmt.Sprintf("Team %d", t.ID)
}

func formatPlainStatus(status api.MatchStatus, liveTime *string) string {
	switch status {
	case api.MatchStatusLive:
		if liveTime != nil && strings.TrimSpace(*liveTime) != "" {
			return fmt.Sprintf("(LIVE %s)", strings.TrimSpace(*liveTime))
		}
		return "(LIVE)"
	case api.MatchStatusFinished:
		if liveTime != nil && strings.TrimSpace(*liveTime) != "" {
			return fmt.Sprintf("(%s)", strings.TrimSpace(*liveTime))
		}
		return "(FT)"
	case api.MatchStatusPostponed:
		return "(postponed)"
	case api.MatchStatusCancelled:
		return "(cancelled)"
	default:
		return "(not started)"
	}
}
