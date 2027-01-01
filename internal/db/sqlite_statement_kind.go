package db

import (
	"regexp"
	"strings"
)

// statementKind tells what a statement does to the write lock of SQLite.
type statementKind int

const (
	// statementWrites is the zero value: what is not known to read waits for a turn.
	statementWrites statementKind = iota
	statementReads
	statementBegins
	statementEnds
)

// writesInside finds the statement after the common table expressions.
var writesInside = regexp.MustCompile(`(?i)\b(insert|update|delete|replace\s+into)\b`)

func statementKindOf(query string) statementKind {
	query = strings.TrimRight(skipSQLComments(query), "; \t\r\n")
	word := query
	if end := strings.IndexFunc(query, func(r rune) bool { return (r|0x20) < 'a' || (r|0x20) > 'z' }); end >= 0 {
		word = query[:end]
	}
	switch strings.ToUpper(word) {
	case "SELECT", "VALUES", "EXPLAIN":
		if strings.Contains(query, ";") { // Perhaps a second statement.
			return statementWrites
		}
		return statementReads
	case "WITH":
		if strings.Contains(query, ";") || writesInside.MatchString(query) {
			return statementWrites
		}
		return statementReads
	case "BEGIN":
		return statementBegins
	case "COMMIT", "END":
		return statementEnds
	case "ROLLBACK":
		if len(strings.Fields(query)) > 2 { // ROLLBACK TO keeps the transaction.
			return statementWrites
		}
		return statementEnds
	default:
		return statementWrites
	}
}

// skipSQLComments drops what stands before the first word, such as the name that
// sqlc puts above each query.
func skipSQLComments(query string) string {
	for {
		query = strings.TrimLeft(query, "; \t\r\n")
		var end string
		switch {
		case strings.HasPrefix(query, "--"):
			end = "\n"
		case strings.HasPrefix(query, "/*"):
			end = "*/"
		default:
			return query
		}
		_, rest, found := strings.Cut(query, end)
		if !found {
			return ""
		}
		query = rest
	}
}
