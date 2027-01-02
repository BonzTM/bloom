package definition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// maxFormFields and maxFormBytes are far above the form of a login. A hostile page has more.
	maxFormFields = 200
	maxFormBytes  = 64 << 10
)

// ErrNoForm reports a page without the form of the definition, or without one of its fields.
var ErrNoForm = errors.New("the page does not have the login form")

// Form is the form of a login as its page has it. Fill puts the name and the password in.
type Form struct {
	// Action is where the page sends the form. It can be relative, or empty for the page itself.
	Action string `json:"action"`
	// Base is where a relative action or picture starts, when the page says so. It can be
	// relative too.
	Base   string      `json:"base"`
	Fields []FormField `json:"fields"`
	// Names are the fields for the inputs of the definition, in their order.
	Names []string `json:"names"`
	// Picture is nil when a person does not have to read one.
	Picture *FormPicture `json:"picture"`
}

// FormField is one field of a form.
type FormField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// FormPicture is the picture in a form. Its address is as the page has it, and can be empty.
type FormPicture struct {
	Address string `json:"address"`
	// Field takes what the picture shows.
	Field string `json:"field"`
}

// set puts one field in the place of all with its name.
func (f *Form) set(name, value string) {
	f.Fields = slices.DeleteFunc(f.Fields, func(field FormField) bool { return field.Name == name })
	f.Fields = append(f.Fields, FormField{name, value})
}

func (f *Form) tooLarge() bool {
	size := 0
	for _, field := range f.Fields {
		size += len(field.Name) + len(field.Value)
	}
	return len(f.Fields) > maxFormFields || size > maxFormBytes
}

// ByForm reports whether the site wants the form of a page, and not only its fields.
func (s Site) ByForm() bool {
	return s.Definition.Login != nil && s.Definition.Login.method() == loginByForm
}

// FormRequest gets the page with the form.
func (s Site) FormRequest(ctx context.Context, now time.Time) (Request, Run, error) {
	run := s.loginRun(now)
	request, err := s.request(ctx, run, Path{Path: s.Definition.Login.Path, OwnInputsOnly: true})
	if err == nil {
		err = fillHeaders(ctx, run, s.Definition.Login.Headers, request.Header)
	}
	return request, run, err
}

func (s Site) loginRun(now time.Time) Run {
	return Run{Now: now, Values: s.values(core.IndexerQuery{Mode: core.IndexerSearchText}), Encoding: s.Definition.Charset, Budget: NewBudget(maxOutputBytes)}
}

// ReadForm finds the form in its page, with the fields that the definition names.
func (r *Reader) ReadForm(ctx context.Context, d *Definition, run Run, page []byte) (form Form, err error) {
	err = r.onPage(ctx, d, run, page, func(ctx context.Context, reader *answerReader, root xmlElement) error {
		place, findErr := reader.formOf(ctx, root.node)
		if findErr != nil {
			return findErr
		}
		form = Form{Action: attribute(place, "action"), Base: baseOf(root.node), Fields: entriesOf(fieldsOf(root.node, place))}
		if form.tooLarge() {
			return ErrTooMuchOutput
		}
		if findErr = reader.nameFields(ctx, root, place, &form); findErr != nil {
			return findErr
		}
		form.Picture, findErr = reader.pictureOf(ctx, root, place)
		return findErr
	})
	return form, err
}

func (a *answerReader) formOf(ctx context.Context, page *html.Node) (*html.Node, error) {
	wanted := a.definition.Login.Form
	if wanted == nil {
		any, err := newSelector(Template{Source: "form"}, AnswerHTML)
		if err != nil {
			return nil, err
		}
		wanted = &any
	}
	return a.first(ctx, page, *wanted)
}

func (a *answerReader) first(ctx context.Context, below *html.Node, wanted Selector) (*html.Node, error) {
	selector, err := a.selector(ctx, wanted)
	if err != nil {
		return nil, err
	}
	found, err := matchesBelow(ctx, below, selector.CSS, 1)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNoForm
	}
	return found[0], nil
}

// nameFields puts what the definition reads on the page over the fields of the page, and finds
// the fields for its inputs.
func (a *answerReader) nameFields(ctx context.Context, page xmlElement, place *html.Node, form *Form) error {
	login := a.definition.Login
	for _, field := range login.SelectorInputs {
		value, err := a.field(ctx, page, field.Block)
		if err != nil {
			return errors.Join(ErrNoForm, err)
		}
		form.set(field.Name, value)
	}
	for _, input := range login.Inputs {
		name, err := a.nameOf(ctx, page, place, input.Name, input.Field)
		if err != nil {
			return err
		}
		form.Names = append(form.Names, name)
	}
	return nil
}

// fieldsOf are the elements that can be a field of this form. Old pages have the form in a table,
// where a browser ends it at once, and takes what follows as its fields. So for a form without
// any, the ones up to the next form belong to it.
func fieldsOf(page, form *html.Node) []*html.Node {
	var own, beside []*html.Node
	for node := range form.Descendants() {
		if isField(node) {
			own = append(own, node)
		}
	}
	if len(own) > 0 {
		return own
	}
	isAfter := false
	for node := range page.Descendants() {
		switch {
		case node == form:
			isAfter = true
		case isAfter && node.Type == html.ElementNode && node.Data == "form":
			return beside
		case isAfter && isField(node):
			beside = append(beside, node)
		}
	}
	return beside
}

func isField(node *html.Node) bool {
	return node.Type == html.ElementNode && slices.Contains([]string{"input", "button", "textarea", "select"}, node.Data)
}

func isSubmit(node *html.Node) bool {
	kind := strings.ToLower(attribute(node, "type"))
	return kind == "submit" && (node.Data == "input" || node.Data == "button") || node.Data == "button" && kind == ""
}

// baseOf is the address of the first <base> that has one.
func baseOf(page *html.Node) string {
	for node := range page.Descendants() {
		if node.Type == html.ElementNode && node.Data == "base" && has(node, "href") {
			return strings.TrimSpace(attribute(node, "href"))
		}
	}
	return ""
}

// nameOf is the name of a field, which a definition can also find by a selector.
func (a *answerReader) nameOf(ctx context.Context, page xmlElement, place *html.Node, name string, field *Selector) (string, error) {
	if field == nil {
		return name, nil
	}
	found, err := a.nearForm(ctx, page, place, *field)
	if err != nil {
		return "", err
	}
	if name = attribute(found, "name"); name == "" {
		return "", ErrNoForm
	}
	return name, nil
}

// nearForm looks in the form first. Old pages have the form in a table, and its fields beside it.
func (a *answerReader) nearForm(ctx context.Context, page xmlElement, place *html.Node, wanted Selector) (*html.Node, error) {
	found, err := a.first(ctx, place, wanted)
	if errors.Is(err, ErrNoForm) {
		found, err = a.first(ctx, page.node, wanted)
	}
	return found, err
}

// pictureOf returns nil for a page without the picture. A site can turn it off.
func (a *answerReader) pictureOf(ctx context.Context, page xmlElement, place *html.Node) (*FormPicture, error) {
	captcha := a.definition.Login.Captcha
	if captcha == nil {
		return nil, nil //nolint:nilnil // No picture is an ordinary page.
	}
	found, err := a.nearForm(ctx, page, place, captcha.Selector)
	if errors.Is(err, ErrNoForm) {
		return nil, nil //nolint:nilnil // The same.
	}
	if err != nil {
		return nil, err
	}
	picture := &FormPicture{Address: strings.TrimSpace(attribute(found, "src"))}
	picture.Field, err = a.nameOf(ctx, page, place, captcha.Input, captcha.Field)
	return picture, err
}

// FillForm puts the name and the password into the form, and what a person read in its picture.
func (s Site) FillForm(ctx context.Context, run Run, form Form, answer string) (Form, error) {
	inputs := s.Definition.Login.Inputs
	if len(form.Names) != len(inputs) {
		return Form{}, ErrNoForm
	}
	form.Fields = slices.Clone(form.Fields)
	for index, input := range inputs {
		value, err := run.Fill(ctx, input.Value)
		if err != nil {
			return Form{}, fmt.Errorf("input %s: %w", input.Name, err)
		}
		form.set(form.Names[index], value)
	}
	if form.Picture != nil {
		form.set(form.Picture.Field, answer)
	}
	if form.tooLarge() {
		return Form{}, ErrTooMuchOutput
	}
	return form, nil
}

// LoginValues are what the operator entered of the login: the name, the password, and a code.
func (s Site) LoginValues(ctx context.Context, run Run) ([]string, error) {
	var values []string
	for _, input := range s.Definition.Login.Inputs {
		if !strings.Contains(input.Value.Source, ".Config.") {
			continue
		}
		value, err := run.Fill(ctx, input.Value)
		if err != nil {
			return nil, fmt.Errorf("input %s: %w", input.Name, err)
		}
		if value != "" {
			values = append(values, value)
		}
	}
	return values, nil
}

// entriesOf are the fields that a browser sends after a click on the first button: see
// "constructing the entry list" in the HTML standard.
func entriesOf(fields []*html.Node) []FormField {
	var entries []FormField
	clicked := false
	for _, node := range fields {
		if has(node, "disabled") || len(entries) > maxFormFields {
			continue
		}
		name := attribute(node, "name")
		if isSubmit(node) {
			isFirst := !clicked
			if clicked = true; !isFirst {
				continue
			}
		}
		if name == "" {
			continue // A button without a name was clicked all the same.
		}
		if value, ok := valueOf(node); ok {
			entries = append(entries, FormField{name, value})
		}
	}
	return entries
}

// valueOf is what a browser sends for a field, or false when it sends none.
func valueOf(node *html.Node) (value string, ok bool) {
	switch node.Data {
	case "textarea":
		return textOf(node), true
	case "select":
		return chosen(node)
	}
	value = attribute(node, "value")
	if isSubmit(node) {
		return value, true
	}
	switch strings.ToLower(attribute(node, "type")) {
	case "checkbox", "radio":
		if !has(node, "value") {
			value = "on"
		}
		return value, has(node, "checked")
	case "button", "reset", "image", "file":
		return "", false
	}
	return value, node.Data == "input"
}

// chosen is the option that the page has chosen, or the first one.
func chosen(list *html.Node) (value string, ok bool) {
	for node := range list.Descendants() {
		if node.Type != html.ElementNode || node.Data != "option" || ok && !has(node, "selected") {
			continue
		}
		if value, ok = attribute(node, "value"), true; !has(node, "value") {
			value = strings.TrimSpace(textOf(node))
		}
		if has(node, "selected") {
			break
		}
	}
	return value, ok
}

func textOf(node *html.Node) string {
	var text strings.Builder
	for below := range node.Descendants() {
		if below.Type == html.TextNode {
			text.WriteString(below.Data)
		}
	}
	return text.String()
}

func has(node *html.Node, name string) bool {
	return slices.ContainsFunc(node.Attr, func(one html.Attribute) bool { return one.Key == name })
}

func attribute(node *html.Node, name string) string {
	for _, one := range node.Attr {
		if one.Key == name {
			return one.Val
		}
	}
	return ""
}

// SubmitRequest sends the form of the page at this address. The submit path of a definition
// stands in place of what the page says.
func (s Site) SubmitRequest(ctx context.Context, run Run, form Form, page string) (Request, error) {
	address, err := s.formAddress(ctx, run, form, page)
	if err != nil {
		return Request{}, err
	}
	parts := make([]string, 0, len(form.Fields))
	for _, field := range form.Fields {
		name, nameErr := run.changeURL("urlencode", field.Name)
		value, valueErr := run.changeURL("urlencode", field.Value)
		if err = errors.Join(nameErr, valueErr); err != nil {
			return Request{}, fmt.Errorf("field of the form: %w", err)
		}
		parts = append(parts, name+"="+value)
	}
	request := Request{Method: http.MethodPost, URL: address, Form: []byte(strings.Join(parts, "&"))}
	if request.Header, err = s.header(ctx, run); err == nil {
		err = fillHeaders(ctx, run, s.Definition.Login.Headers, request.Header)
	}
	if request.Header.Get("Referer") == "" {
		request.Header.Set("Referer", page)
	}
	return request, err
}

func (s Site) formAddress(ctx context.Context, run Run, form Form, page string) (string, error) {
	if submit := s.Definition.Login.SubmitPath; submit.Source != "" {
		path, err := run.forAddress().Fill(ctx, submit)
		if err != nil {
			return "", fmt.Errorf("submit path: %w", err)
		}
		return s.resolve(path)
	}
	return form.Resolve(page, form.Action)
}

// Resolve is an address of the form as a browser reads it on the page. It can lead to another
// host: who makes the call looks at the whole address.
func (f *Form) Resolve(page, address string) (string, error) {
	base, err := url.Parse(page)
	if err != nil {
		return "", fmt.Errorf("address of the login form: %w", core.ErrInvalidArgument)
	}
	target, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return "", ErrNoForm
	}
	// The base of the page is for an address, and not for a form without one.
	if start, baseErr := url.Parse(f.Base); baseErr == nil && target.String() != "" {
		base = base.ResolveReference(start)
	}
	return base.ResolveReference(target).String(), nil
}
