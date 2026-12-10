package database

import (
	"strings"
)

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func LikePattern(query string) string {
	return "%" + likeEscaper.Replace(query) + "%"
}

func MatchPhrase(query string) string {
	return `"` + strings.ReplaceAll(query, `"`, " ") + `"`
}
