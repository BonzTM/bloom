package db

import (
	"regexp"
	"slices"
	"strings"
)

// statementKind tells what the queue may assume about a statement. Only what is
// surely known gets another kind than the zero value.
type statementKind int

const (
	// statementUnknown waits for a turn, and its connection is checked afterwards
	// for a transaction that it left open.
	statementUnknown statementKind = iota
	// statementReads is one statement that surely does not write.
	statementReads
	// statementWrites is one statement that surely opens no transaction.
	statementWrites
	statementBegins
	statementEnds
)

// sqlSpace is what SQLite skips between words.
const sqlSpace = " \t\n\f\r"

// writeWords finds a word that a statement with common table expressions needs to
// write. A column or a comment with such a word only makes a read wait.
var writeWords = regexp.MustCompile(`(?i)\b(insert|update|delete|replace)\b`)

func statementKindOf(query string) statementKind {
	query = strings.TrimRight(skipSQLComments(query), ";"+sqlSpace)
	if strings.Contains(query, ";") {
		return statementUnknown // Perhaps a second statement.
	}
	words := strings.FieldsFunc(strings.ToUpper(query[:min(len(query), 64)]), isSQLSpace)
	if len(words) == 0 {
		return statementUnknown
	}
	switch words[0] {
	case "SELECT", "VALUES", "EXPLAIN":
		return statementReads
	case "WITH":
		if writeWords.MatchString(query) {
			return statementWrites
		}
		return statementReads
	case "INSERT", "UPDATE", "DELETE", "REPLACE":
		return statementWrites
	case "BEGIN":
		return wholeStatement(words, statementBegins, "DEFERRED", "IMMEDIATE", "EXCLUSIVE")
	case "COMMIT", "END", "ROLLBACK":
		return wholeStatement(words, statementEnds)
	default:
		return statementUnknown
	}
}

// wholeStatement returns the kind when nothing else stands after the first word
// than one of the modes and TRANSACTION.
func wholeStatement(words []string, kind statementKind, modes ...string) statementKind {
	rest := words[1:]
	if len(rest) > 0 && slices.Contains(modes, rest[0]) {
		rest = rest[1:]
	}
	if len(rest) == 0 || slices.Equal(rest, []string{"TRANSACTION"}) {
		return kind
	}
	return statementUnknown
}

func isSQLSpace(r rune) bool { return strings.ContainsRune(sqlSpace, r) }

// skipSQLComments drops what stands before the first word, such as the name that
// sqlc puts above each query.
func skipSQLComments(query string) string {
	for {
		query = strings.TrimLeft(query, ";"+sqlSpace)
		var end string
		switch {
		case strings.HasPrefix(query, "--"):
			end = "\n"
		case strings.HasPrefix(query, "/*"):
			end = "*/"
			query = query[len("/*"):]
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
