package definition

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

// categoryNumbers are the common numbers of the main categories, from the description of
// Newznab. Numbers below them differ between sites, and only anime is in the description
// of Torznab.
var categoryNumbers = map[string]int{
	"Console": 1000, "Movies": 2000, "Audio": 3000, "PC": 4000, "TV": 5000, "TV/Anime": 5070, "XXX": 6000, "Books": 7000, "Other": 8000,
}

// categoryNumber is the one of a common category, or of the main one above it.
func categoryNumber(common string) int {
	if number, exact := categoryNumbers[common]; exact {
		return number
	}
	main, _, _ := strings.Cut(common, "/")
	return categoryNumbers[main]
}

// build makes a result of the fields that Bloom uses.
func (a *answerReader) build(values map[string]string, categories []string) (*Result, core.IndexerSkip) {
	value := func(name string) string { return values["Result."+name] }
	result := &Result{
		Title: value("title"), Details: value("details"), Download: value("download"), Magnet: value("magnet"), InfoHash: value("infohash"),
		Categories: a.commonCategories(categories, value("categorydesc")),
		Seeders:    parseCount(value("seeders")), Peers: parseCount(value("peers")),
		Seeding: core.SeedingWish(value("minimumseedtime"), value("minimumratio")),
	}
	if result.Title == "" {
		return nil, core.IndexerSkipTitle
	}
	if result.Download == "" && result.Magnet == "" && result.InfoHash == "" {
		return nil, core.IndexerSkipLink
	}
	if size := value("size"); size != "" {
		bytes, ok := parseSize(size)
		if !ok {
			return nil, core.IndexerSkipSize
		}
		result.Size = bytes
	}
	if date, ok := ParseDate(value("date"), a.run.Now); ok {
		result.PublishedAt = date
	}
	if leechers := parseCount(value("leechers")); leechers != nil {
		if result.Seeders != nil {
			*leechers += *result.Seeders
		}
		result.Peers = leechers
	}
	return result, ""
}

// commonCategories finds the categories of the site by their IDs, or by the description.
func (a *answerReader) commonCategories(ids []string, description string) []int {
	return a.definition.commonNumbers(ids, description)
}

// CommonNumbers returns the common categories of one of the site, by its ID or its
// description.
func (d *Definition) CommonNumbers(id, description string) []int {
	return d.commonNumbers([]string{id}, description)
}

func (d *Definition) commonNumbers(ids []string, description string) []int {
	var numbers []int
	for _, category := range d.Capabilities.Categories {
		if !slices.Contains(ids, category.ID) && (description == "" || category.Description != description) {
			continue
		}
		if number := categoryNumber(category.Common); !slices.Contains(numbers, number) {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

var (
	// "1,234.5 MB", "1.234,5 MB", "1 234 MB", or bytes without a unit. French sites write "Mo".
	// A minus sign before the number makes it useless, and is found for that.
	sizeText  = regexp.MustCompile(`(?i)(-?)\s*(\d{1,3}(?:[ \x{a0}\x{202f}]\d{3})+(?:[.,]\d+)?|\d[\d.,]*)[\s\x{a0}]*(?:([KMGTP]?)i?[BO]\b|$)`)
	countText = regexp.MustCompile(`-?\s*\d[\d., \x{a0}]*`)
)

// parseSize reads the size that a person sees. A kilobyte has 1,024 bytes there.
func parseSize(text string) (int64, bool) {
	parts := sizeText.FindStringSubmatch(text)
	if parts == nil || parts[1] != "" {
		return 0, false
	}
	number, err := strconv.ParseFloat(plainNumber(parts[2]), 64)
	if err != nil {
		return 0, false
	}
	if parts[3] != "" {
		number *= float64(int64(1) << (10 * (1 + strings.Index("KMGTP", strings.ToUpper(parts[3])))))
	}
	return int64(number), number < 1<<60
}

// plainNumber writes a number with a dot before its decimals. The last of two kinds of
// signs stands before the decimals. A comma with three digits after it does not, and a
// sign that is there twice does not either.
func plainNumber(text string) string {
	text = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "").Replace(strings.TrimRight(text, ".,"))
	last := strings.LastIndexAny(text, ".,")
	if last < 0 {
		return text
	}
	sign := text[last : last+1]
	both := strings.Contains(text, ".") && strings.Contains(text, ",")
	isDecimal := strings.Count(text, sign) == 1 && (both || sign == "." || len(text)-last-1 != 3)
	whole, decimals := text, ""
	if isDecimal {
		whole, decimals = text[:last], "."+text[last+1:]
	}
	return strings.NewReplacer(".", "", ",", "").Replace(whole) + decimals
}

// parseCount reads a whole number, such as "1,234" or "7 seeders". Some sites send -1 for a
// number that they do not know.
func parseCount(text string) *int {
	number := countText.FindString(text)
	if strings.HasPrefix(number, "-") {
		return nil
	}
	digits := strings.Map(func(character rune) rune {
		if character < '0' || character > '9' {
			return -1
		}
		return character
	}, number)
	count, err := strconv.Atoi(digits)
	if err != nil {
		return nil
	}
	return &count
}
