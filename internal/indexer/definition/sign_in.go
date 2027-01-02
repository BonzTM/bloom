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

// Login has the settings that the login sends, such as the name and the password.
func (s Site) Login() map[string]string {
	login := map[string]string{}
	for _, setting := range s.Definition.Settings {
		isSent := slices.ContainsFunc(s.Definition.Login.Inputs, func(input Input) bool { return input.Value.uses(setting.Name) })
		if isSent && !setting.OneTime() {
			login[setting.Name] = s.entered(setting)
		}
	}
	return login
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
