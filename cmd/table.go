package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/0xjuanma/golazo/internal/api"
	"github.com/0xjuanma/golazo/internal/data"
	"github.com/0xjuanma/golazo/internal/fotmob"
	"github.com/spf13/cobra"
)

const (
	maxTableTop        = 100
	tableFetchTimeout  = 20 * time.Second
)

// TableFetcher fetches standings entries for a given league ID.
type TableFetcher interface {
	LeagueTable(ctx context.Context, leagueID int, leagueName string) ([]api.LeagueTableEntry, error)
}

type tableOptions struct {
	leagues  []string
	team     string
	top      int
	timeout  time.Duration
	jsonOut  bool
	plainOut bool
	mock     bool
}

type tableDeps struct {
	newFetcher func() TableFetcher
	mockData   func(int) ([]api.LeagueTableEntry, bool)
}

func defaultTableDeps() tableDeps {
	return tableDeps{
		newFetcher: func() TableFetcher {
			return fotmob.NewClientWithOptions(fotmob.WithoutEmptyCache())
		},
		mockData: data.MockStandings,
	}
}

func newTableCmd() *cobra.Command {
	return newTableCmdWithDeps(defaultTableDeps())
}

func newTableCmdWithDeps(deps tableDeps) *cobra.Command {
	opts := &tableOptions{}

	cmd := &cobra.Command{
		Use:           "table",
		Aliases:       []string{"standings"},
		Short:         "Show football league standings without launching the TUI",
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
			"  golazo table",
			"  golazo table --league \"2. bundesliga\" --top 6",
			"  golazo table --team \"St. Pauli\"",
			"  golazo table --league 54 --json",
		}, "\n"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTable(cmd, opts, deps)
		},
	}

	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return &exitError{code: 2, err: err}
	})

	cmd.Flags().StringSliceVarP(&opts.leagues, "league", "l", nil, "League ID(s) or name(s), repeatable or comma-separated (default: 54, or 54,146 with --team)")
	cmd.Flags().StringVar(&opts.team, "team", "", "Filter standings rows by team name or ID (e.g. \"St. Pauli\", \"8152\")")
	cmd.Flags().IntVar(&opts.top, "top", 0, "Show only the top N rows (1..100)")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", tableFetchTimeout, "HTTP fetch timeout (1s..60s)")
	cmd.Flags().BoolVar(&opts.jsonOut, "json", false, "Output structured JSON")
	cmd.Flags().BoolVar(&opts.plainOut, "plain", false, "Output plain text (default)")
	cmd.Flags().BoolVar(&opts.mock, "mock", false, "Use deterministic in-memory mock standings without network or disk access")

	return cmd
}

func runTable(cmd *cobra.Command, opts *tableOptions, deps tableDeps) error {
	if opts.jsonOut && opts.plainOut {
		return &exitError{code: 2, err: fmt.Errorf("--json and --plain are mutually exclusive")}
	}
	if opts.top < 0 || opts.top > maxTableTop {
		return &exitError{code: 2, err: fmt.Errorf("--top must be between 1 and %d (got %d)", maxTableTop, opts.top)}
	}
	if opts.top > 0 && strings.TrimSpace(opts.team) != "" {
		return &exitError{code: 2, err: fmt.Errorf("--top and --team are mutually exclusive")}
	}
	if opts.timeout < time.Second || opts.timeout > 60*time.Second {
		return &exitError{code: 2, err: fmt.Errorf("--timeout must be between 1s and 60s (got %s)", opts.timeout)}
	}

	leagueFlagChanged := cmd.Flags().Changed("league")
	if leagueFlagChanged && len(opts.leagues) == 0 {
		return &exitError{code: 2, err: fmt.Errorf("--league cannot be empty")}
	}

	rawLeagues := opts.leagues
	if !leagueFlagChanged {
		if strings.TrimSpace(opts.team) != "" {
			rawLeagues = []string{"54", "146"}
		} else {
			rawLeagues = []string{"54"}
		}
	}

	resolvedLeagues, err := resolveLeagues(rawLeagues)
	if err != nil {
		return &exitError{code: 2, err: err}
	}

	// Validation succeeded: runtime errors should not dump CLI usage help.
	cmd.SilenceUsage = true

	type leagueTableResult struct {
		entries []api.LeagueTableEntry
		err     error
	}
	results := make([]leagueTableResult, len(resolvedLeagues))

	if opts.mock {
		mockFn := deps.mockData
		if mockFn == nil {
			mockFn = data.MockStandings
		}
		for i, lg := range resolvedLeagues {
			entries, ok := mockFn(lg.ID)
			if !ok {
				results[i] = leagueTableResult{err: fmt.Errorf("no mock table data available for league %d", lg.ID)}
				continue
			}
			results[i] = leagueTableResult{entries: entries}
		}
	} else {
		newFetcher := deps.newFetcher
		if newFetcher == nil {
			newFetcher = defaultTableDeps().newFetcher
		}
		fetcher := newFetcher()

		fetchCtx, cancel := context.WithTimeout(cmd.Context(), opts.timeout)
		defer cancel()

		var wg sync.WaitGroup
		for i, lg := range resolvedLeagues {
			wg.Add(1)
			go func(idx int, info data.LeagueInfo) {
				defer wg.Done()
				entries, fetchErr := fetcher.LeagueTable(fetchCtx, info.ID, info.Name)
				results[idx] = leagueTableResult{entries: entries, err: fetchErr}
			}(i, lg)
		}
		wg.Wait()
	}

	warnings := make([]string, 0)
	tables := make([]tableLeagueOutput, 0, len(resolvedLeagues))
	successCount := 0
	autoFilterEmpty := !leagueFlagChanged && strings.TrimSpace(opts.team) != ""

	for i, res := range results {
		lg := resolvedLeagues[i]
		if res.err != nil {
			warnings = append(warnings, fmt.Sprintf("league %d (%s): %v", lg.ID, lg.Name, res.err))
			continue
		}
		successCount++
		totalTeams := len(res.entries)

		filtered := make([]api.LeagueTableEntry, 0, len(res.entries))
		for _, entry := range res.entries {
			if strings.TrimSpace(opts.team) != "" && !matchTeamQuery(entry.Team, opts.team) {
				continue
			}
			filtered = append(filtered, entry)
		}
		if opts.top > 0 && opts.top < len(filtered) {
			filtered = filtered[:opts.top]
		}
		if autoFilterEmpty && len(filtered) == 0 {
			continue
		}

		tables = append(tables, tableLeagueOutput{
			League:     lg,
			TotalTeams: totalTeams,
			Entries:    filtered,
		})
	}

	if successCount == 0 {
		return &exitError{
			code: 1,
			err:  fmt.Errorf("failed to fetch standings data: %s", strings.Join(warnings, "; ")),
		}
	}

	for _, w := range warnings {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}

	if opts.jsonOut {
		return writeTableJSON(cmd.OutOrStdout(), opts, resolvedLeagues, tables, warnings)
	}
	return writeTablePlain(cmd.OutOrStdout(), opts, tables)
}

type tableLeagueOutput struct {
	League     data.LeagueInfo
	TotalTeams int
	Entries    []api.LeagueTableEntry
}

type tableJSONOutput struct {
	Query    tableQueryJSON        `json:"query"`
	Tables   []tableLeagueJSONItem `json:"tables"`
	Warnings []string              `json:"warnings"`
}

type tableQueryJSON struct {
	Leagues []matchdayLeagueRefJSON `json:"leagues"`
	Team    string                  `json:"team"`
	Top     int                     `json:"top"`
	Mock    bool                    `json:"mock"`
}

type tableLeagueJSONItem struct {
	League     matchdayLeagueRefJSON `json:"league"`
	TotalTeams int                   `json:"total_teams"`
	Entries    []api.LeagueTableEntry `json:"entries"`
}

func writeTableJSON(
	w io.Writer,
	opts *tableOptions,
	leagues []data.LeagueInfo,
	tables []tableLeagueOutput,
	warnings []string,
) error {
	leagueRefs := make([]matchdayLeagueRefJSON, 0, len(leagues))
	for _, lg := range leagues {
		leagueRefs = append(leagueRefs, matchdayLeagueRefJSON{
			ID:      lg.ID,
			Name:    lg.Name,
			Country: lg.Country,
		})
	}

	items := make([]tableLeagueJSONItem, 0, len(tables))
	for _, tbl := range tables {
		entries := tbl.Entries
		if entries == nil {
			entries = []api.LeagueTableEntry{}
		}
		items = append(items, tableLeagueJSONItem{
			League: matchdayLeagueRefJSON{
				ID:      tbl.League.ID,
				Name:    tbl.League.Name,
				Country: tbl.League.Country,
			},
			TotalTeams: tbl.TotalTeams,
			Entries:    entries,
		})
	}

	if warnings == nil {
		warnings = []string{}
	}

	payload := tableJSONOutput{
		Query: tableQueryJSON{
			Leagues: leagueRefs,
			Team:    strings.TrimSpace(opts.team),
			Top:     opts.top,
			Mock:    opts.mock,
		},
		Tables:   items,
		Warnings: warnings,
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

func writeTablePlain(w io.Writer, opts *tableOptions, tables []tableLeagueOutput) error {
	if len(tables) == 0 {
		if team := strings.TrimSpace(opts.team); team != "" {
			_, err := fmt.Fprintf(w, "No standings found for %q.\n", team)
			return err
		}
		_, err := fmt.Fprintln(w, "No standings available.")
		return err
	}

	for idx, tbl := range tables {
		if idx > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "Standings: %s (%s, %d teams)\n", tbl.League.Name, tbl.League.Country, tbl.TotalTeams); err != nil {
			return err
		}
		if len(tbl.Entries) == 0 {
			if team := strings.TrimSpace(opts.team); team != "" {
				if _, err := fmt.Fprintf(w, "No matching team %q in %s.\n", team, tbl.League.Name); err != nil {
					return err
				}
				continue
			}
			if _, err := fmt.Fprintln(w, "No standings entries."); err != nil {
				return err
			}
			continue
		}

		if _, err := fmt.Fprintf(w, " %2s  %-24s %2s  %2s  %2s  %2s   %5s  %3s  %3s\n",
			"#", "Team", "P", "W", "D", "L", "GF:GA", "GD", "Pts"); err != nil {
			return err
		}
		for _, e := range tbl.Entries {
			name := displayTeamName(e.Team)
			if len(name) > 24 {
				runes := []rune(name)
				if len(runes) > 24 {
					name = string(runes[:23]) + "…"
				}
			}
			gfga := fmt.Sprintf("%d:%d", e.GoalsFor, e.GoalsAgainst)
			if _, err := fmt.Fprintf(w, "%3d  %-24s %2d  %2d  %2d  %2d  %6s  %3d  %3d\n",
				e.Position, name, e.Played, e.Won, e.Drawn, e.Lost, gfga, e.GoalDifference, e.Points); err != nil {
				return err
			}
		}
	}

	return nil
}
