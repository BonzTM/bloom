package definition

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"
)

// SignsIn reports whether the site takes a name and a password, and gives a session for them.
func (s Site) SignsIn() bool {
	return s.Definition.Login != nil && slices.Contains([]string{loginByPost, loginByForm}, s.Definition.Login.method())
}

// UsedCode tells that the last sign-in had a code of an app, and that there is no new one: the
// setting is there, and empty.
func (s Site) UsedCode() bool {
	return slices.ContainsFunc(s.Definition.Settings, func(setting Setting) bool {
		entered, ok := s.Settings[setting.Name]
		return ok && entered == "" && setting.OneTime()
	})
}

// Login has the settings that the sign-in sends, such as the name and the password, wherever the
// definition puts them.
func (s Site) Login() map[string]string {
	sent, login := s.Definition.Login.templates(), map[string]string{}
	for _, setting := range s.Definition.Settings {
		isSent := slices.ContainsFunc(sent, func(template Template) bool { return template.uses(setting.Name) })
		if isSent && !setting.OneTime() {
			login[setting.Name] = s.entered(setting)
		}
	}
	return login
}

// templates are all that decide what a sign-in sends, and where.
func (l Login) templates() []Template {
	all := []Template{l.Path, l.SubmitPath}
	for _, input := range slices.Concat(l.Inputs, l.Headers) {
		all = append(all, input.Value)
	}
	for _, field := range l.SelectorInputs {
		all = append(all, field.Block.templates()...)
	}
	return all
}

func (b Block) templates() []Template {
	var all []Template
	for _, text := range []*Template{b.Text, b.Default} {
		if text != nil {
			all = append(all, *text)
		}
	}
	for _, selector := range []*Selector{b.Selector, b.Remove} {
		if selector != nil {
			all = append(all, selector.Source)
		}
	}
	for _, one := range b.Case {
		if all = append(all, one.Value); one.Selector != nil {
			all = append(all, one.Selector.Source)
		}
	}
	for _, filter := range b.Filters {
		all = append(all, filter.Args...)
	}
	return all
}

// With is the same site with other settings.
func (s Site) With(settings map[string]string) Site {
	s.Settings = settings
	return s
}

// SignInRequest has the name and the password in its form.
func (s Site) SignInRequest(ctx context.Context, now time.Time) (Request, Run, error) {
	login := s.Definition.Login
	run := s.loginRun(now)
	address, err := run.forAddress().Fill(ctx, login.Path)
	if err != nil {
		return Request{}, run, fmt.Errorf("path: %w", err)
	}
	inputs, err := s.inputs(ctx, run, Path{Inputs: login.Inputs, OwnInputsOnly: true, KeepsEmpty: true})
	if err != nil {
		return Request{}, run, err
	}
	request, err := s.assemble(address, http.MethodPost, inputs)
	if err != nil {
		return Request{}, run, err
	}
	if request.Header, err = s.header(ctx, run); err == nil {
		err = fillHeaders(ctx, run, login.Headers, request.Header)
	}
	return request, run, err
}

// ShowsLoginForm reports whether a page asks for a password.
func (r *Reader) ShowsLoginForm(ctx context.Context, d *Definition, run Run, page []byte) (bool, error) {
	field, err := newSelector(Template{Source: `input[type="password"]`}, AnswerHTML)
	if err != nil {
		return false, err
	}
	return r.pageHas(ctx, d, run, page, []ErrorRule{{Selector: field}})
}
