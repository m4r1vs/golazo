package data

import "github.com/0xjuanma/golazo/internal/api"

// MockStandings returns deterministic in-memory league standings for major leagues
// (Bundesliga 54, 2. Bundesliga 146, Premier League 47, La Liga 87).
// Knockout cups (e.g. DFB Pokal 209) return nil, false. Never touches disk.
func MockStandings(leagueID int) ([]api.LeagueTableEntry, bool) {
	switch leagueID {
	case 54:
		return []api.LeagueTableEntry{
			{Position: 1, Team: api.Team{ID: 9823, Name: "Bayern München", ShortName: "Bayern"}, Played: 12, Won: 10, Drawn: 2, Lost: 0, GoalsFor: 36, GoalsAgainst: 11, GoalDifference: 25, Points: 32},
			{Position: 2, Team: api.Team{ID: 8178, Name: "Bayer Leverkusen", ShortName: "Leverkusen"}, Played: 12, Won: 8, Drawn: 3, Lost: 1, GoalsFor: 28, GoalsAgainst: 15, GoalDifference: 13, Points: 27},
			{Position: 3, Team: api.Team{ID: 9789, Name: "Borussia Dortmund", ShortName: "Dortmund"}, Played: 12, Won: 7, Drawn: 3, Lost: 2, GoalsFor: 25, GoalsAgainst: 14, GoalDifference: 11, Points: 24},
			{Position: 4, Team: api.Team{ID: 178475, Name: "RB Leipzig", ShortName: "Leipzig"}, Played: 12, Won: 7, Drawn: 2, Lost: 3, GoalsFor: 22, GoalsAgainst: 13, GoalDifference: 9, Points: 23},
			{Position: 5, Team: api.Team{ID: 10269, Name: "VfB Stuttgart", ShortName: "Stuttgart"}, Played: 12, Won: 6, Drawn: 3, Lost: 3, GoalsFor: 23, GoalsAgainst: 17, GoalDifference: 6, Points: 21},
			{Position: 6, Team: api.Team{ID: 8358, Name: "SC Freiburg", ShortName: "Freiburg"}, Played: 12, Won: 6, Drawn: 2, Lost: 4, GoalsFor: 18, GoalsAgainst: 16, GoalDifference: 2, Points: 20},
		}, true
	case 146:
		return []api.LeagueTableEntry{
			{Position: 1, Team: api.Team{ID: 9790, Name: "Hamburger SV", ShortName: "HSV"}, Played: 13, Won: 8, Drawn: 3, Lost: 2, GoalsFor: 27, GoalsAgainst: 14, GoalDifference: 13, Points: 27},
			{Position: 2, Team: api.Team{ID: 9904, Name: "Hannover 96", ShortName: "Hannover"}, Played: 13, Won: 8, Drawn: 2, Lost: 3, GoalsFor: 22, GoalsAgainst: 13, GoalDifference: 9, Points: 26},
			{Position: 3, Team: api.Team{ID: 8194, Name: "Fortuna Düsseldorf", ShortName: "Düsseldorf"}, Played: 13, Won: 7, Drawn: 3, Lost: 3, GoalsFor: 21, GoalsAgainst: 15, GoalDifference: 6, Points: 24},
			{Position: 11, Team: api.Team{ID: 8152, Name: "St. Pauli", ShortName: "St. Pauli"}, Played: 13, Won: 3, Drawn: 6, Lost: 4, GoalsFor: 16, GoalsAgainst: 18, GoalDifference: -2, Points: 15},
			{Position: 12, Team: api.Team{ID: 10189, Name: "Schalke 04", ShortName: "Schalke"}, Played: 13, Won: 4, Drawn: 2, Lost: 7, GoalsFor: 19, GoalsAgainst: 24, GoalDifference: -5, Points: 14},
		}, true
	case 47:
		return []api.LeagueTableEntry{
			{Position: 1, Team: api.Team{ID: 8650, Name: "Liverpool", ShortName: "Liverpool"}, Played: 13, Won: 10, Drawn: 2, Lost: 1, GoalsFor: 28, GoalsAgainst: 10, GoalDifference: 18, Points: 32},
			{Position: 2, Team: api.Team{ID: 9825, Name: "Arsenal", ShortName: "Arsenal"}, Played: 13, Won: 8, Drawn: 3, Lost: 2, GoalsFor: 26, GoalsAgainst: 14, GoalDifference: 12, Points: 27},
			{Position: 3, Team: api.Team{ID: 8456, Name: "Manchester City", ShortName: "Man City"}, Played: 13, Won: 8, Drawn: 2, Lost: 3, GoalsFor: 25, GoalsAgainst: 15, GoalDifference: 10, Points: 26},
		}, true
	case 87:
		return []api.LeagueTableEntry{
			{Position: 1, Team: api.Team{ID: 8634, Name: "Barcelona", ShortName: "Barcelona"}, Played: 14, Won: 11, Drawn: 1, Lost: 2, GoalsFor: 40, GoalsAgainst: 14, GoalDifference: 26, Points: 34},
			{Position: 2, Team: api.Team{ID: 8633, Name: "Real Madrid", ShortName: "Real Madrid"}, Played: 14, Won: 10, Drawn: 2, Lost: 2, GoalsFor: 31, GoalsAgainst: 13, GoalDifference: 18, Points: 32},
		}, true
	default:
		return nil, false
	}
}
