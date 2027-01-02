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

// Form is what a browser would send for the form of a login, with the name and the password.
type Form struct {
	// Action is where the page sends the form. It can be relative, or empty for the page itself.
	Action string
	Fields []FormField
}

// FormField is one field of a form.
type FormField struct{ Name, Value string }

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

// ReadForm finds the form in its page and fills it in.
func (r *Reader) ReadForm(ctx context.Context, d *Definition, run Run, page []byte) (form Form, err error) {
	err = r.onPage(ctx, d, run, page, func(ctx context.Context, reader *answerReader, root xmlElement) error {
		place, findErr := reader.formOf(ctx, root.node)
		if findErr != nil {
			return findErr
		}
		form = Form{Action: attribute(place, "action"), Fields: entriesOf(place)}
		if form.tooLarge() {
			return ErrTooMuchOutput
		}
		return reader.fillIn(ctx, root, place, &form)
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

// fillIn puts what the definition says over what the page has.
func (a *answerReader) fillIn(ctx context.Context, page xmlElement, place *html.Node, form *Form) error {
	login := a.definition.Login
	for _, field := range login.SelectorInputs {
		value, err := a.field(ctx, page, field.Block)
		if err != nil {
			return errors.Join(ErrNoForm, err)
		}
		form.set(field.Name, value)
	}
	for _, input := range login.Inputs {
		name := input.Name
		if input.Field != nil {
			found, err := a.first(ctx, place, *input.Field)
			if errors.Is(err, ErrNoForm) { // Old pages have the form in a table, and its fields beside it.
				found, err = a.first(ctx, page.node, *input.Field)
			}
			if err != nil {
				return err
			}
			if name = attribute(found, "name"); name == "" {
				return ErrNoForm
			}
		}
		value, err := a.run.Fill(ctx, input.Value)
		if err != nil {
			return fmt.Errorf("input %s: %w", input.Name, err)
		}
		form.set(name, value)
	}
	if form.tooLarge() {
		return ErrTooMuchOutput
	}
	return nil
}

// entriesOf are the fields that a browser sends after a click on the first button: see
// "constructing the entry list" in the HTML standard.
func entriesOf(form *html.Node) []FormField {
	var entries []FormField
	clicked := false
	for node := range form.Descendants() {
		name := attribute(node, "name")
		if node.Type != html.ElementNode || name == "" || has(node, "disabled") || len(entries) > maxFormFields {
			continue
		}
		switch node.Data {
		case "input", "button":
			kind := strings.ToLower(attribute(node, "type"))
			value := attribute(node, "value")
			switch {
			case kind == "checkbox" || kind == "radio":
				if !has(node, "checked") {
					continue
				}
				if !has(node, "value") {
					value = "on"
				}
			case kind == "submit" || node.Data == "button" && kind == "":
				if clicked {
					continue
				}
				clicked = true
			case kind == "button" || kind == "reset" || kind == "image" || kind == "file" || node.Data == "button":
				continue
			}
			entries = append(entries, FormField{name, value})
		case "textarea":
			entries = append(entries, FormField{name, textOf(node)})
		case "select":
			if value, ok := chosen(node); ok {
				entries = append(entries, FormField{name, value})
			}
		}
	}
	return entries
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
	base, err := url.Parse(page)
	if err != nil {
		return "", fmt.Errorf("address of the login form: %w", core.ErrInvalidArgument)
	}
	action, err := url.Parse(strings.TrimSpace(form.Action))
	if err != nil {
		return "", ErrNoForm
	}
	return base.ResolveReference(action).String(), nil
}
