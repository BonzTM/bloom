package core

// MaxMetadataPersonTitles bounds the titles that identify a person in a search result.
const MaxMetadataPersonTitles = 3

// MetadataPersonMatch is a person a search found, with the titles that tell
// them apart from namesakes.
type MetadataPersonMatch struct {
	ID          int
	Name        string
	Department  string
	ProfilePath string
	KnownFor    []string
}

// MetadataSearchPage is one bounded provider search page.
type MetadataSearchPage struct {
	Titles     []MetadataTitle
	People     []MetadataPersonMatch
	Page       int
	TotalPages int
}

// MetadataSearchResults is one caller-specific search page.
type MetadataSearchResults struct {
	Titles     []MetadataDiscoverItem
	People     []MetadataPersonMatch
	Page       int
	TotalPages int
}
