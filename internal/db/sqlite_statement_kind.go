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
	// statementControls begins or ends a transaction, or a part of one.
	statementControls
)

// sqlSpace is what SQLite skips between words.
const sqlSpace = " \t\n\f\r"

var (
	controlWords = []string{"BEGIN", "COMMIT", "END", "ROLLBACK", "SAVEPOINT", "RELEASE"}
	writeWords   = []string{"INSERT", "UPDATE", "DELETE", "REPLACE"}
	readWords    = []string{"SELECT", "VALUES", "EXPLAIN", "WITH"}
	// writesInside finds a word that a statement with common table expressions needs
	// to write. A column or a comment with such a word only makes a read wait.
	writesInside = regexp.MustCompile(`(?i)\b(` + strings.Join(writeWords, "|") + `)\b`)
)

// statementKindOf looks at the first word. A semicolon inside a text literal also makes a
// statement unknown, and a single write then commits under the deadline of its caller.
func statementKindOf(query string) statementKind {
	query = strings.TrimRight(skipSQLComments(query), ";"+sqlSpace)
	word := query
	if end := strings.IndexFunc(query, func(r rune) bool { return (r|0x20) < 'a' || (r|0x20) > 'z' }); end >= 0 {
		word = query[:end]
	}
	word = strings.ToUpper(word)
	switch {
	case slices.Contains(controlWords, word):
		return statementControls
	case strings.Contains(query, ";"): // Perhaps a second statement.
		return statementUnknown
	case slices.Contains(writeWords, word), word == "WITH" && writesInside.MatchString(query):
		return statementWrites
	case slices.Contains(readWords, word):
		return statementReads
	default:
		return statementUnknown
	}
}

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
