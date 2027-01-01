package core

import (
	"cmp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RepairText removes zero bytes, which PostgreSQL refuses, and replaces invalid UTF-8 by
// U+FFFD. Never use it for an identifier: a changed one can name something else.
func RepairText(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, "\uFFFD"), "\x00", "")
}

// DisplayText also makes one space of other control characters, and cuts long text at a
// whole character. Text without a fault stays as it is, also its spaces.
func DisplayText(value string) string {
	value = RepairText(value)
	if stringsIndexControl(value) >= 0 {
		value = strings.TrimSpace(strings.Join(strings.FieldsFunc(value, unicode.IsControl), " "))
	}
	if len(value) <= MaxCatalogTextBytes {
		return value
	}
	if value = strings.TrimSpace(value); len(value) <= MaxCatalogTextBytes {
		return value
	}
	cut := MaxCatalogTextBytes
	for !utf8.RuneStart(value[cut]) {
		cut--
	}
	return strings.TrimSpace(value[:cut])
}

// DisplayTitle returns a neutral title when nothing of it is readable, so that the play
// stays. A title that was never there stays empty.
func DisplayTitle(title, itemType string) string {
	if readable := DisplayText(title); readable != "" || title == "" {
		return readable
	}
	return cmp.Or(DisplayText(itemType), "Unknown title")
}
