package data

import (
	"time"

	"github.com/0xjuanma/golazo/internal/api"
)

// MockMatchdayMatches returns deterministic in-memory mock fixtures anchored to now's
// local calendar day for Bundesliga (54), 2. Bundesliga (146), DFB Pokal (209), and
// major European leagues. Never touches disk or user configuration directories.
func MockMatchdayMatches(now time.Time) []api.Match {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	tomorrow := today.AddDate(0, 0, 1)
	dayAfter := today.AddDate(0, 0, 2)

	bundesliga := api.League{ID: 54, Name: "Bundesliga", Country: "Germany", CountryCode: "GER"}
	bundesliga2 := api.League{ID: 146, Name: "2. Bundesliga", Country: "Germany", CountryCode: "GER"}
	dfbPokal := api.League{ID: 209, Name: "DFB Pokal", Country: "Germany", CountryCode: "GER"}
	premierLeague := api.League{ID: 47, Name: "Premier League", Country: "England", CountryCode: "ENG"}
	laLiga := api.League{ID: 87, Name: "La Liga", Country: "Spain", CountryCode: "ESP"}
	ucl := api.League{ID: 42, Name: "UEFA Champions League", Country: "Europe", CountryCode: "INT"}

	return []api.Match{
		// Yesterday
		{
			ID:        9101,
			League:    bundesliga,
			HomeTeam:  api.Team{ID: 8358, Name: "SC Freiburg", ShortName: "Freiburg"},
			AwayTeam:  api.Team{ID: 10269, Name: "VfB Stuttgart", ShortName: "Stuttgart"},
			Status:    api.MatchStatusFinished,
			HomeScore: intPtr(1),
			AwayScore: intPtr(1),
			MatchTime: timePtr(yesterday.Add(20*time.Hour + 30*time.Minute)),
			Round:     "12",
			PageURL:   "/matches/sc-freiburg-vs-vfb-stuttgart/mock9101",
		},
		{
			ID:        9102,
			League:    bundesliga2,
			HomeTeam:  api.Team{ID: 9790, Name: "Hamburger SV", ShortName: "HSV"},
			AwayTeam:  api.Team{ID: 8194, Name: "Fortuna Düsseldorf", ShortName: "Düsseldorf"},
			Status:    api.MatchStatusFinished,
			HomeScore: intPtr(2),
			AwayScore: intPtr(0),
			MatchTime: timePtr(yesterday.Add(18*time.Hour + 30*time.Minute)),
			Round:     "13",
			PageURL:   "/matches/hamburger-sv-vs-fortuna-dusseldorf/mock9102",
		},

		// Today
		{
			ID:        9201,
			League:    bundesliga2,
			HomeTeam:  api.Team{ID: 8152, Name: "FC St. Pauli", ShortName: "St. Pauli"},
			AwayTeam:  api.Team{ID: 8480, Name: "Dynamo Dresden", ShortName: "Dresden"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(today.Add(13 * time.Hour)),
			Round:     "13",
			PageURL:   "/matches/st-pauli-vs-dynamo-dresden/mock9201",
		},
		{
			ID:        9202,
			League:    bundesliga2,
			HomeTeam:  api.Team{ID: 9904, Name: "Hannover 96", ShortName: "Hannover"},
			AwayTeam:  api.Team{ID: 10189, Name: "Schalke 04", ShortName: "Schalke"},
			Status:    api.MatchStatusLive,
			HomeScore: intPtr(1),
			AwayScore: intPtr(0),
			LiveTime:  stringPtr("42'"),
			MatchTime: timePtr(today.Add(13*time.Hour + 30*time.Minute)),
			Round:     "13",
			PageURL:   "/matches/hannover-96-vs-schalke-04/mock9202",
		},
		{
			ID:        9203,
			League:    bundesliga,
			HomeTeam:  api.Team{ID: 9789, Name: "Borussia Dortmund", ShortName: "Dortmund"},
			AwayTeam:  api.Team{ID: 8178, Name: "Bayer Leverkusen", ShortName: "Leverkusen"},
			Status:    api.MatchStatusLive,
			HomeScore: intPtr(2),
			AwayScore: intPtr(1),
			LiveTime:  stringPtr("67'"),
			MatchTime: timePtr(today.Add(15*time.Hour + 30*time.Minute)),
			Round:     "12",
			PageURL:   "/matches/borussia-dortmund-vs-bayer-leverkusen/mock9203",
		},
		{
			ID:        9204,
			League:    bundesliga,
			HomeTeam:  api.Team{ID: 9823, Name: "Bayern München", ShortName: "Bayern"},
			AwayTeam:  api.Team{ID: 178475, Name: "RB Leipzig", ShortName: "Leipzig"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(today.Add(18*time.Hour + 30*time.Minute)),
			Round:     "12",
			PageURL:   "/matches/bayern-munchen-vs-rb-leipzig/mock9204",
		},
		{
			ID:        9205,
			League:    premierLeague,
			HomeTeam:  api.Team{ID: 9825, Name: "Arsenal", ShortName: "Arsenal"},
			AwayTeam:  api.Team{ID: 8650, Name: "Liverpool", ShortName: "Liverpool"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(today.Add(17*time.Hour + 30*time.Minute)),
			Round:     "13",
			PageURL:   "/matches/arsenal-vs-liverpool/mock9205",
		},
		{
			ID:        9206,
			League:    laLiga,
			HomeTeam:  api.Team{ID: 8633, Name: "Real Madrid", ShortName: "Real Madrid"},
			AwayTeam:  api.Team{ID: 8634, Name: "Barcelona", ShortName: "Barcelona"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(today.Add(21 * time.Hour)),
			Round:     "14",
			PageURL:   "/matches/real-madrid-vs-barcelona/mock9206",
		},
		{
			ID:        9207,
			League:    ucl,
			HomeTeam:  api.Team{ID: 8456, Name: "Manchester City", ShortName: "Man City"},
			AwayTeam:  api.Team{ID: 8636, Name: "Inter", ShortName: "Inter"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(today.Add(21 * time.Hour)),
			Round:     "5",
			PageURL:   "/matches/manchester-city-vs-inter/mock9207",
		},

		// Tomorrow
		{
			ID:        9301,
			League:    bundesliga,
			HomeTeam:  api.Team{ID: 9810, Name: "Eintracht Frankfurt", ShortName: "Frankfurt"},
			AwayTeam:  api.Team{ID: 9788, Name: "Borussia Mönchengladbach", ShortName: "Gladbach"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(tomorrow.Add(15*time.Hour + 30*time.Minute)),
			Round:     "12",
			PageURL:   "/matches/eintracht-frankfurt-vs-borussia-monchengladbach/mock9301",
		},
		{
			ID:        9302,
			League:    bundesliga,
			HomeTeam:  api.Team{ID: 8722, Name: "1. FC Köln", ShortName: "Köln"},
			AwayTeam:  api.Team{ID: 9905, Name: "1. FSV Mainz 05", ShortName: "Mainz"},
			Status:    api.MatchStatusPostponed,
			MatchTime: timePtr(tomorrow.Add(17*time.Hour + 30*time.Minute)),
			Round:     "12",
			PageURL:   "/matches/1-fc-koln-vs-mainz-05/mock9302",
		},
		{
			ID:        9303,
			League:    dfbPokal,
			HomeTeam:  api.Team{ID: 8152, Name: "FC St. Pauli", ShortName: "St. Pauli"},
			AwayTeam:  api.Team{ID: 8697, Name: "Werder Bremen", ShortName: "Bremen"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(tomorrow.Add(20*time.Hour + 45*time.Minute)),
			Round:     "Round of 16",
			PageURL:   "/matches/st-pauli-vs-werder-bremen/mock9303",
		},

		// Day +2
		{
			ID:        9401,
			League:    dfbPokal,
			HomeTeam:  api.Team{ID: 9823, Name: "Bayern München", ShortName: "Bayern"},
			AwayTeam:  api.Team{ID: 9789, Name: "Borussia Dortmund", ShortName: "Dortmund"},
			Status:    api.MatchStatusNotStarted,
			MatchTime: timePtr(dayAfter.Add(20*time.Hour + 45*time.Minute)),
			Round:     "Round of 16",
			PageURL:   "/matches/bayern-munchen-vs-borussia-dortmund/mock9401",
		},
		{
			ID:        9402,
			League:    bundesliga2,
			HomeTeam:  api.Team{ID: 8177, Name: "Hertha BSC", ShortName: "Hertha"},
			AwayTeam:  api.Team{ID: 8295, Name: "Karlsruher SC", ShortName: "Karlsruhe"},
			Status:    api.MatchStatusCancelled,
			MatchTime: timePtr(dayAfter.Add(18*time.Hour + 30*time.Minute)),
			Round:     "13",
			PageURL:   "/matches/hertha-bsc-vs-karlsruher-sc/mock9402",
		},
	}
}
