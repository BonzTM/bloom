package access

import (
	"archive/zip"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// Result is what one call answered and what came with it.
type Result struct {
	Began  time.Time
	Status int
	Body   []byte
	Found  []records.Difference
	Calls  []string // What outside services got, with the content from the second line.
	Logs   []string // The entries of the security log.
	People []string // Who can or cannot sign in at a media server any more.
}

// Outcome describes a result without the parts that differ each time.
type Outcome struct {
	Decision string   // The status, and the code of an error.
	Sees     []string // The records that the answer names, with their number.
	Fields   []string // The fields of the answer.
	Lists    []string // The length of each list in the answer.
	Changes  []string // The changed records, and the calls to outside services.
	Logs     []string // The entries of the security log. A refusal names the permission.
	// Unclear has the changed records that the matrix cannot tell from others, because
	// not all records with their names changed.
	Unclear []string
	// SignIn has the changes to how or whether somebody signs in.
	SignIn []string
	// Answer has every value of the answer.
	Answer string
	// Detail has every value of the answer and of the changes. Two ways of signing
	// in must give the same one.
	Detail string
}

// Observe describes a result for a person who knows records by these names.
func Observe(names Names, known Known, start records.Snapshot, result Result) (Outcome, error) {
	m := newMasker(names, known, result.Began)
	m.nameNewRows(result.Found)
	outcome := Outcome{Decision: strconv.Itoa(result.Status), Logs: result.Logs, SignIn: signInChanges(result)}
	value, err := content(result.Body)
	if err != nil {
		return outcome, fmt.Errorf("read the answer: %w", err)
	}
	if failure, ok := value.(map[string]any); ok && result.Status >= 400 {
		outcome.Decision += fmt.Sprint(" ", failure["code"])
		if id, isText := failure["request_id"].(string); isText && id != "" {
			failure["request_id"] = "(masked)"
		}
	}
	fields, lists := map[string]bool{}, map[string]int{}
	text, err := json.Marshal(m.walk("", value, fields, lists))
	if err != nil {
		return outcome, fmt.Errorf("write the answer: %w", err)
	}
	outcome.Answer = string(text)
	outcome.Sees = seen(outcome.Answer)
	if result.Status < 400 { // An error has the same fields for everybody.
		outcome.Fields = slices.Sorted(maps.Keys(fields))
		for _, list := range slices.Sorted(maps.Keys(lists)) {
			outcome.Lists = append(outcome.Lists, fmt.Sprintf("%s %d", cmp.Or(list, "."), lists[list]))
		}
	}
	changes, details := m.changes(result.Found)
	outcome.Unclear = m.unclear(result.Found, start)
	for _, call := range m.sorted(result.Calls) {
		target, _, _ := strings.Cut(call, "\n")
		changes, details = append(changes, forMatrix(target)), append(details, call)
	}
	outcome.Changes = changes
	outcome.Detail = strings.Join(slices.Concat([]string{outcome.Decision, string(text)}, details, outcome.Logs), "\n")
	return outcome, nil
}

// content reads JSON, and the rows of an export. Anything else is named by its bytes.
func content(body []byte) (any, error) {
	if len(body) == 0 {
		return nil, nil
	}
	if bytes.HasPrefix(body, []byte("PK")) {
		return zipContent(body)
	}
	if values, err := jsonValues(body); err == nil {
		if len(values) == 1 {
			return values[0], nil
		}
		return values, nil
	}
	if utf8.Valid(body) && bytes.Contains(body, []byte(",")) {
		return csvRows(body)
	}
	return fmt.Sprintf("%d bytes, %x", len(body), sha256.Sum256(body)), nil
}

// jsonValues reads one value, or one in each line.
func jsonValues(body []byte) ([]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	values := []any{}
	for {
		var value any
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
}

func csvRows(body []byte) (any, error) {
	lines, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte("\ufeff")))).ReadAll()
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(lines))
	for _, line := range lines[1:] {
		row := map[string]any{}
		for index, column := range lines[0] {
			row[column] = line[index]
		}
		rows = append(rows, row)
	}
	return map[string]any{"columns": strings.Join(lines[0], " "), "rows": rows}, nil
}

func zipContent(body []byte) (any, error) {
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, err
	}
	files := map[string]any{}
	for _, entry := range archive.File {
		if entry.Name == "backup.json" {
			// It has every record of everybody. TestRestore compares them, and a new column
			// says nothing about who may have the file.
			return map[string]any{"a backup": true}, nil
		}
		file, err := entry.Open()
		if err != nil {
			return nil, err
		}
		text, err := io.ReadAll(io.LimitReader(file, 1<<20))
		if err = errors.Join(err, file.Close()); err != nil {
			return nil, err
		}
		if strings.HasSuffix(entry.Name, ".jsonl") {
			files[entry.Name], err = jsonValues(text) // Also one line is a list.
		} else {
			files[entry.Name], err = content(text)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name, err)
		}
	}
	return files, nil
}

// walk masks each value, and collects the fields and the lengths of the lists.
func (m *masker) walk(path string, value any, fields map[string]bool, lists map[string]int) any {
	switch value := value.(type) {
	case map[string]any:
		masked := make(map[string]any, len(value))
		for _, name := range slices.Sorted(maps.Keys(value)) {
			key := m.mask(name)
			fields[path+"."+forMatrix(key)] = true
			masked[key] = m.walk(path+"."+forMatrix(key), value[name], fields, lists)
			if name == "active_seconds" {
				masked[key] = "<seconds>" // The clock of a watch that runs during the check.
			}
		}
		return masked
	case []any:
		lists[path] += len(value)
		masked := make([]any, 0, len(value))
		for _, child := range value {
			masked = append(masked, m.walk(path+"[]", child, fields, lists))
		}
		return masked
	case string:
		return m.mask(value)
	case json.Number:
		return m.mask(value.String())
	default:
		return value
	}
}

// CollectFields adds the path of each field. The entries of a list count as one.
func CollectFields(path string, value any, names map[string]bool) {
	switch value := value.(type) {
	case map[string]any:
		for name, child := range value {
			names[path+"."+name] = true
			CollectFields(path+"."+name, child, names)
		}
	case []any:
		for _, child := range value {
			CollectFields(path+"[]", child, names)
		}
	}
}

// seen counts different records with one name, so that one that is missing shows.
func seen(text string) []string {
	found := named.FindAllString(text, -1)
	slices.Sort(found)
	found = slices.Compact(found)
	for index, name := range found {
		found[index] = forMatrix(name)
	}
	return counted(found)
}

// plain writes a stored value the same way for both databases.
func plain(literal string) string {
	if text, quoted := strings.CutPrefix(strings.TrimPrefix(literal, "E"), "'"); quoted {
		literal = strings.ReplaceAll(strings.TrimSuffix(text, "'"), "''", "'")
	}
	switch literal {
	case "true":
		return "1"
	case "false":
		return "0"
	default:
		return literal
	}
}

// nameNewRows names each new record by its table, so that what belongs to it says so.
func (m *masker) nameNewRows(found []records.Difference) {
	rows := map[string]string{} // The identifier by the masked row, which is not random.
	m.rough = true
	for index, d := range found {
		if d.What == records.NewRow && d.After["id"] != "" {
			rows[d.Table+" "+m.mask(rowText(d.After))+fmt.Sprintf(" %04d", index)] = plain(d.After["id"])
		}
	}
	m.rough = false
	for _, text := range slices.Sorted(maps.Keys(rows)) {
		table, _, _ := strings.Cut(text, " ")
		if value := canonical(rows[text]); m.fresh[value] == "" {
			m.fresh[value] = m.next("new " + table)
		}
	}
}

// rowText writes each column that has a value.
func rowText(row records.Row) string {
	var parts []string
	for _, column := range slices.Sorted(maps.Keys(row)) {
		if value := plain(row[column]); !slices.Contains([]string{"", "0", "NULL"}, value) {
			parts = append(parts, column+"="+value)
		}
	}
	return strings.Join(parts, " ")
}

// changes returns one line for each changed record, without what differs in each
// installation, and one with all its values.
func (m *masker) changes(found []records.Difference) (lines, details []string) {
	columns := map[string][]string{}
	var raw []string
	for _, d := range found {
		switch d.What {
		case records.NewRow:
			raw = append(raw, "+"+d.Table+"("+rowText(d.After)+")")
		case records.LostRow:
			raw = append(raw, "-"+d.Table+"("+rowText(d.Before)+")")
		default:
			record := d.Table + "\x00" + d.Key
			columns[record] = append(columns[record], d.Column+"="+plain(d.After[d.Column]))
			if len(columns[record]) == 1 {
				columns[record][0] = "~" + d.Table + m.about(d) + " " + columns[record][0]
			}
		}
	}
	for _, changed := range columns {
		raw = append(raw, strings.Join(changed, " "))
	}
	details = m.sorted(raw)
	for _, detail := range details {
		line := forMatrix(detail)
		if table, _, _ := strings.Cut(detail, "("); strings.HasPrefix(detail, "-") && len(seen(detail)) > 0 {
			line = table + "(" + strings.Join(seen(detail), " ") + ")" // Its names tell which one it was.
		}
		lines = append(lines, line)
	}
	return counted(lines), details
}

// unclear finds changed records whose names fit more records than changed. The wrong
// one of several could then change, and the matrix would be the same.
func (m *masker) unclear(found []records.Difference, start records.Snapshot) []string {
	changed := map[string]map[string]map[string]bool{} // Keys by table and name.
	for _, d := range found {
		if d.What == records.NewRow {
			continue
		}
		if changed[d.Table] == nil {
			changed[d.Table] = map[string]map[string]bool{}
		}
		name := m.about(d)
		if changed[d.Table][name] == nil {
			changed[d.Table][name] = map[string]bool{}
		}
		changed[d.Table][name][d.Key] = true
	}
	var unclear []string
	for table, names := range changed {
		same := map[string]int{}
		for key, row := range start[table].Rows {
			same[m.about(records.Difference{Table: table, Key: key, Before: row})]++
		}
		for name, keys := range names {
			if same[name] > len(keys) {
				unclear = append(unclear, fmt.Sprintf("%s%s: %d of %d", table, name, len(keys), same[name]))
			}
		}
	}
	slices.Sort(unclear)
	return unclear
}

// about names the record that changed: by its key, or by what belongs to it.
func (m *masker) about(d records.Difference) string {
	found := seen(m.mask(d.Key))
	if len(found) == 0 {
		found = seen(m.mask(rowText(d.Before)))
	}
	if len(found) == 0 {
		return "(" + strings.ReplaceAll(forMatrix(m.mask(d.Key)), "'", "") + ")"
	}
	return "(" + strings.Join(found, " ") + ")"
}

// sorted masks texts in an order that does not depend on a random value.
func (m *masker) sorted(texts []string) []string {
	m.rough = true
	slices.Sort(texts)
	slices.SortStableFunc(texts, func(a, b string) int { return cmp.Compare(m.mask(a), m.mask(b)) })
	m.rough = false
	masked := make([]string, 0, len(texts))
	for _, text := range texts {
		masked = append(masked, m.mask(text))
	}
	slices.Sort(masked) // Two that differ only in a new value came in any order.
	return masked
}

// counted sorts lines and writes equal ones once, with their number.
func counted(lines []string) []string {
	slices.Sort(lines)
	var result []string
	for start := 0; start < len(lines); {
		end := start
		for end < len(lines) && lines[end] == lines[start] {
			end++
		}
		line := lines[start]
		if end-start > 1 {
			line += fmt.Sprintf(" x%d", end-start)
		}
		result, start = append(result, line), end
	}
	return result
}
