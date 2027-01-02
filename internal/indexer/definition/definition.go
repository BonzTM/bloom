// Package definition reads the file that describes a site without an API: how to
// sign in, search, and read its answers. The file is data from outside. Reading
// checks all of it and runs none of it.
package definition

import (
	"time"

	"github.com/andybalholm/cascadia"
	"golang.org/x/text/encoding"
)

// AnswerType is the format of the answer to a search.
type AnswerType string

// The formats of an answer.
const (
	AnswerHTML AnswerType = "html"
	AnswerJSON AnswerType = "json"
	AnswerXML  AnswerType = "xml"
)

// Definition is one site. Each template, selector, and expression in it is parsed.
type Definition struct {
	ID, Name, Description, Language string
	// Type is public, semi-private, or private.
	Type string
	// Encoding is the one of pages and forms, as the site names it.
	Encoding string
	// Charset is the same, ready to use. It is nil for UTF-8.
	Charset encoding.Encoding
	// Links are the addresses of the site. The first one is the default.
	Links, LegacyLinks []string
	// Replaces has the earlier IDs of this site.
	Replaces []string
	// Certificates are fingerprints that the file names. Nothing uses them.
	Certificates    []string
	RequestDelay    time.Duration
	FollowRedirect  bool
	TestLinkTorrent bool
	Settings        []Setting
	Capabilities    Capabilities
	Login           *Login
	Search          Search
	Download        *Download
}

// Setting is one value that the operator enters.
type Setting struct {
	Name, Type, Label string
	// Default is empty for a secret, also when the file has one: the operator enters it. For a
	// select it is always one of the options: the first one when the file names none of them.
	Default string
	Options []Option
}

// Option is one choice of a setting.
type Option struct{ Value, Label string }

// Capabilities is what the site offers.
type Capabilities struct {
	Categories []Category
	// Modes has the parameters of each kind of search.
	Modes                             map[string][]string
	AllowRawSearch, AllowTVSearchIMDb bool
}

// Category connects a category of the site with a common one, such as Movies/HD.
type Category struct {
	ID, Common, Description string
	Default                 bool
}

// Input is one named value of a request. The order is the one of the file.
type Input struct {
	Name  string
	Value Template
	// Field finds the field of a form that Name describes. It is nil when Name is a name.
	Field *Selector
}

// Login is how to sign in.
type Login struct {
	// Method is get, post, form, or cookie.
	Method           string
	Path, SubmitPath Template
	// Form finds the form of the page.
	Form    *Selector
	Inputs  []Input
	Headers []Input
	Cookies []string
	// InputsAreSelectors says that the names of Inputs find fields of the form.
	InputsAreSelectors bool
	SelectorInputs     []Field
	Captcha            *Captcha
	Errors             []ErrorRule
	Test               *LoginTest
}

// Captcha is the picture that a person must read.
type Captcha struct {
	Selector Selector
	// Input is the field of the form for the answer, and Field finds it, as for Input.
	Input string
	Field *Selector
}

// LoginTest shows whether the account is signed in.
type LoginTest struct {
	Path     Template
	Selector *Selector
}

// ErrorRule finds the message of a page that reports a failure.
type ErrorRule struct {
	Selector Selector
	Message  *Block
}

// Search is how to search and how to read the results.
type Search struct {
	Answer           AnswerType
	Paths            []Path
	Inputs, Headers  []Input
	KeywordsFilters  []Filter
	AllowEmptyInputs bool
	Errors           []ErrorRule
	Rows             Rows
	Fields           []Field
}

// Path is one request of a search.
type Path struct {
	Path Template
	// Method is get or post in each branch, in any case of letters, or empty for get.
	Method Template
	Inputs []Input
	// OwnInputsOnly leaves out the inputs of the search.
	OwnInputsOnly bool
	// KeepsEmpty sends the empty inputs too, as a browser does with a form.
	KeepsEmpty     bool
	FollowRedirect bool
	// Categories limits the request to searches in these.
	Categories []string
	// NoResults is the answer without results. It is nil when the file does not say it.
	NoResults *string
}

// Rows finds the results in an answer.
type Rows struct {
	Selector Selector
	// After is how many rows belong to the one before.
	After int
	// Attribute is the part of a JSON row that has the values.
	Attribute                string
	Multiple                 bool
	MissingAttributeIsNoRows bool
	Count                    *Selector
	DateHeaders              *Block
	Filters                  []Filter
}

// Field is one value of a result, or one input that a page supplies.
type Field struct {
	Name string
	// Append adds the value to an earlier field with this name.
	Append bool
	Block  Block
}

// Block reads one value: from a fixed text, or from an element.
type Block struct {
	Text      *Template
	Selector  *Selector
	Attribute string
	// Remove finds elements that do not belong to the value.
	Remove   *Selector
	Case     []Case
	Filters  []Filter
	Optional bool
	Default  *Template
}

// Case gives Value when the element matches.
type Case struct {
	// Match is the text of a JSON value, or "*" for everything.
	Match string
	// Selector is nil for "*" and in a JSON answer.
	Selector *Selector
	Value    Template
}

// Download is how to get the file of a result.
type Download struct {
	Method    string
	Headers   []Input
	Before    *Before
	Selectors []Block
	InfoHash  *InfoHash
}

// Before is a request that the site wants before the download.
type Before struct {
	Path   Template
	Method string
	Inputs []Input
}

// InfoHash builds a magnet link from parts of a page.
type InfoHash struct {
	Hash, Title Block
	// FromBefore reads the answer of Before and not the page of the result.
	FromBefore bool
}

// Selector finds elements. With a template in it, it can only be parsed for good
// after the template is filled, so CSS and JSON are nil.
type Selector struct {
	Source Template
	// Answer is the format that the selector is for. CSS for XML needs the tree of
	// parseXML, and has the names in small letters as that tree does.
	Answer AnswerType
	CSS    cascadia.SelectorGroup
	JSON   *JSONPath
}
