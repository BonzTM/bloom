package definition

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2/v2"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Apply sends value through the filters, in their order. A date that a filter cannot
// read stays as it is, so that the next filter can try another form.
func (r Run) Apply(ctx context.Context, value string, filters []Filter) (string, error) {
	for _, filter := range filters {
		arguments := make([]string, 0, len(filter.Args))
		for _, template := range filter.Args {
			argument, err := r.Fill(ctx, template)
			if err != nil {
				return "", fmt.Errorf("filter %s: %w", filter.Name, err)
			}
			arguments = append(arguments, argument)
		}
		var err error
		if value, err = r.apply(ctx, filter, value, arguments); err == nil {
			err = r.Budget.spend(ctx, len(value))
		}
		if err != nil {
			return "", fmt.Errorf("filter %s: %w", filter.Name, err)
		}
	}
	return value, nil
}

func (r Run) apply(ctx context.Context, filter Filter, value string, arguments []string) (string, error) {
	switch filter.Name {
	case "regexp", "re_replace":
		return r.applyExpression(ctx, filter, value, arguments)
	case "replace":
		return r.replaceText(ctx, value, arguments[0], arguments[1])
	case "dateparse", "timeparse", "timeago", "fuzzytime":
		return "", errors.New("dates are not supported yet")
	case "urldecode", "urlencode":
		return r.changeURL(filter.Name, value)
	case "base64decode":
		return decodeBase64(value)
	case "split":
		return splitPart(value, arguments[0], arguments[1])
	case "trim":
		if len(arguments) == 0 {
			return strings.TrimSpace(value), nil
		}
		return strings.Trim(value, firstCharacter(arguments[0])), nil
	default:
		return changeText(filter.Name, value, arguments), nil
	}
}

// changeText has the filters that always work.
func changeText(name, value string, arguments []string) string {
	switch name {
	case "append":
		return value + arguments[0]
	case "prepend":
		return arguments[0] + value
	case "tolower":
		return strings.ToLower(value)
	case "toupper":
		return strings.ToUpper(value)
	case "querystring":
		return queryValue(value, arguments[0])
	case "htmldecode":
		return html.UnescapeString(value)
	case "validfilename":
		return strings.NewReplacer("/", "_", "\x00", "_").Replace(value)
	case "diacritics":
		return withoutMarks(value)
	case "validate":
		return onlyKnownWords(value, arguments[0])
	default: // The reader refuses a file with another filter.
		return value
	}
}

// applyExpression returns the first group of the first match, or replaces every match.
func (r Run) applyExpression(ctx context.Context, filter Filter, value string, arguments []string) (string, error) {
	if filter.Name == "re_replace" {
		return r.replaceMatches(ctx, filter.Expression, value, arguments[1])
	}
	match, err := filter.Expression.FindStringMatch(value)
	if err != nil || match == nil || match.GroupCount() < 2 {
		return "", err
	}
	return match.Groups()[1].String(), nil
}

// replaceMatches replaces one match after the other. It stops in between when the
// output or the time of the answer is used up, which the library cannot do.
func (r Run) replaceMatches(ctx context.Context, expression *regexp2.Regexp, value, replacement string) (string, error) {
	characters := []rune(value)
	var result strings.Builder
	write := func(text string) error {
		if err := r.Budget.spend(ctx, len(text)); err != nil {
			return err
		}
		result.WriteString(text)
		return nil
	}
	copied := 0
	match, err := expression.FindRunesMatch(characters)
	for ; match != nil && err == nil; match, err = expression.FindNextMatch(match) {
		if spent := write(string(characters[copied:match.RuneIndex])); spent != nil {
			return "", spent
		}
		if spent := expand(replacement, match, write); spent != nil {
			return "", spent
		}
		copied = match.RuneIndex + match.RuneLength
	}
	if err != nil {
		return "", err
	}
	return result.String() + string(characters[copied:]), nil
}

// expand writes a replacement with the groups of a match in it: $1, ${1}, ${name}, and
// $$ for a dollar sign. What names no group stays as it is. It writes each piece by
// itself, because a replacement can name a large group many times.
func expand(replacement string, match *regexp2.Match, write func(string) error) error {
	for {
		before, after, found := strings.Cut(replacement, "$")
		if err := write(before); err != nil || !found {
			return err
		}
		text, length := groupText(after, match)
		if err := write(text); err != nil {
			return err
		}
		replacement = after[length:]
	}
}

// groupText reads what follows a dollar sign, and how long it is.
func groupText(after string, match *regexp2.Match) (string, int) {
	if strings.HasPrefix(after, "$") {
		return "$", 1
	}
	if name, _, closed := strings.Cut(strings.TrimPrefix(after, "{"), "}"); closed && after[0] == '{' {
		if group := groupOf(name, match); group != nil {
			return group.String(), len(name) + 2
		}
		return "$", 0
	}
	digits := len(after) - len(strings.TrimLeft(after, "0123456789"))
	for length := min(digits, 4); length > 0; length-- {
		if group := groupOf(after[:length], match); group != nil {
			return group.String(), length
		}
	}
	return "$", 0
}

func groupOf(name string, match *regexp2.Match) *regexp2.Group {
	if number, err := strconv.Atoi(name); err == nil {
		return match.GroupByNumber(number)
	}
	return match.GroupByName(name)
}

func (r Run) replaceText(ctx context.Context, value, before, after string) (string, error) {
	if before == "" {
		return value, nil
	}
	if grows := strings.Count(value, before) * (len(after) - len(before)); grows > 0 {
		if err := r.Budget.spend(ctx, grows); err != nil {
			return "", err
		}
	}
	return strings.ReplaceAll(value, before, after), nil
}

// changeURL uses the encoding of the site, as the pages of the site do.
func (r Run) changeURL(name, value string) (string, error) {
	if name == "urlencode" {
		if r.Encoding != nil {
			encoded, err := r.Encoding.NewEncoder().String(value)
			if err != nil {
				return "", errors.New("the encoding of the site does not have each character")
			}
			value = encoded
		}
		return url.QueryEscape(value), nil
	}
	decoded, err := url.QueryUnescape(value)
	if err != nil {
		return "", errors.New("the value is not encoded for an address")
	}
	if r.Encoding != nil {
		return r.Encoding.NewDecoder().String(decoded)
	}
	return decoded, nil
}

// decodeBase64 accepts both alphabets, with and without the signs at the end.
func decodeBase64(value string) (string, error) {
	value = strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimRight(strings.TrimSpace(value), "="))
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || !utf8.Valid(decoded) {
		return "", errors.New("the value is not text in base64")
	}
	return string(decoded), nil
}

// splitPart counts from 0, or from the end with a negative number.
func splitPart(value, separator, position string) (string, error) {
	index, err := strconv.Atoi(position)
	if err != nil || separator == "" {
		return "", errors.New("it needs a separator and a number")
	}
	parts := strings.Split(value, firstCharacter(separator))
	if index < 0 {
		index += len(parts)
	}
	if index < 0 || index >= len(parts) {
		return "", fmt.Errorf("the value has %d parts, and not part %s", len(parts), position)
	}
	return parts[index], nil
}

func firstCharacter(text string) string {
	_, size := utf8.DecodeRuneInString(text)
	return text[:size]
}

func queryValue(value, name string) string {
	_, query, _ := strings.Cut(value, "?")
	query, _, _ = strings.Cut(query, "#")
	for pair := range strings.SplitSeq(query, "&") {
		key, text, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err != nil || decoded != name {
			continue
		}
		if decoded, err := url.QueryUnescape(text); err == nil {
			return decoded
		}
		return text
	}
	return ""
}

// withoutMarks turns é into e. A letter of its own, such as ł, stays.
func withoutMarks(value string) string {
	changed, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), value)
	if err != nil {
		return value
	}
	return changed
}

// onlyKnownWords keeps the words of a list, as the list writes them. A word of the
// list can have a space in it, which some files write as "_".
func onlyKnownWords(value, list string) string {
	separates := func(character rune) bool { return strings.ContainsRune(",;/|()[]:\n\t", character) }
	known := map[string]string{}
	for _, word := range strings.FieldsFunc(list, separates) {
		word = strings.TrimSpace(strings.ReplaceAll(word, "_", " "))
		known[strings.ToLower(word)] = word
	}
	var found []string
	for _, part := range strings.FieldsFunc(value, separates) {
		part = strings.TrimSpace(strings.ReplaceAll(part, "_", " "))
		if word, ok := known[strings.ToLower(part)]; ok {
			found = append(found, word)
			continue
		}
		for single := range strings.FieldsSeq(part) {
			if word, ok := known[strings.ToLower(single)]; ok {
				found = append(found, word)
			}
		}
	}
	return strings.Join(found, ", ")
}

// smallWords are in so many titles that they say nothing about a match.
var smallWords = map[string]bool{"and": true, "the": true, "an": true, "of": true}

// MatchesWords is the filter andmatch for a row: a title must have two of the words
// of the search, or the only one. Words of one character do not count. The number
// that some files give to the filter has no effect.
func MatchesWords(title, keywords string) bool {
	separates := func(character rune) bool { return !unicode.IsLetter(character) && !unicode.IsNumber(character) }
	title = strings.ToLower(withoutMarks(title))
	words, found := map[string]bool{}, 0
	for _, word := range strings.FieldsFunc(strings.ToLower(withoutMarks(keywords)), separates) {
		if utf8.RuneCountInString(word) < 2 || smallWords[word] || words[word] {
			continue
		}
		words[word] = true
		if strings.Contains(title, word) {
			found++
		}
	}
	return found >= min(len(words), 2)
}
