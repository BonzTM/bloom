package bydefinition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif" // Each of these lets image read the size of one kind of picture.
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// maxPictureBytes and maxPictureSide are far above the picture of a login.
	maxPictureBytes = 256 << 10
	maxPictureSide  = 1000
	// maxKeptForm bounds what goes to the person and back beside the picture.
	maxKeptForm = 32 << 10
	// shortestPart is the least length of a name or a password for finding it inside of another
	// text. A shorter one counts only as a whole.
	shortestPart = 4
)

// keptForm is the form of one picture. The cookies belong to it, because a site can know by them
// which picture it has shown.
type keptForm struct {
	Page    string            `json:"page"`
	Form    definition.Form   `json:"form"`
	Cookies []outbound.Cookie `json:"cookies"`
}

type answeredPicture struct {
	keptForm

	text string
}

// ShowPicture is for a person who waits. When the form has a picture, the next SignIn sends
// nothing and returns it as a *core.IndexerPictureError.
func (c *Client) ShowPicture() { c.showsPicture = true }

// AnswerPicture makes the next SignIn send the login with the form of an IndexerPictureError,
// without asking for the page again.
func (c *Client) AnswerPicture(form []byte, text string) error {
	answered := &answeredPicture{text: strings.TrimSpace(text)}
	if len(form) > maxKeptForm || json.Unmarshal(form, &answered.keptForm) != nil || answered.Page == "" || answered.Form.Picture == nil {
		return errors.New("the form of the picture is not valid") // Without its text.
	}
	c.answered = answered
	return nil
}

// HasPicture reports whether the definition knows a picture at the login. Then Bloom cannot
// always sign in by itself.
func (c *Client) HasPicture() bool {
	return c.site.Definition.Login != nil && c.site.Definition.Login.Captcha != nil
}

// showPicture always returns an error, because the login does not go out. The form is made
// first, so a site whose form is too long gets no further call.
func (c *Client) showPicture(ctx context.Context, run definition.Run, form definition.Form, page string) error {
	kept, err := c.keepForm(ctx, run, form, page)
	if err != nil {
		return err
	}
	address, ok := pictureAddress(page, form)
	if !ok {
		return reply.Failure("login", core.IndexerPictureUnusable)
	}
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	response, done, err := c.receive(ctx, definition.Request{Method: http.MethodGet, URL: address, Header: http.Header{}}, maxPictureBytes)
	defer done()
	if err != nil {
		return unusableWhen(reply.GuardFailure("login", err), core.IndexerTooLarge)
	}
	if limited := c.limitOf(response); limited != nil {
		return limited
	}
	if kind := reply.StatusKind(response.Status); kind != "" {
		if kind != core.IndexerUnavailable {
			kind = core.IndexerPictureUnusable
		}
		return reply.Failure("login", kind)
	}
	kind, ok := pictureType(response.Body)
	if !ok {
		return reply.Failure("login", core.IndexerPictureUnusable)
	}
	return &core.IndexerPictureError{Type: kind, Data: bytes.Clone(response.Body), Form: kept}
}

func unusableWhen(err error, kind core.IndexerErrorKind) error {
	if failed, ok := errors.AsType[*core.IndexerError](err); ok && failed.Kind == kind {
		return reply.Failure("login", core.IndexerPictureUnusable)
	}
	return err
}

// pictureAddress is false for a picture that is no file of a site, such as one that a script
// puts there later.
func pictureAddress(page string, form definition.Form) (string, bool) {
	address, err := form.Resolve(page, form.Picture.Address)
	if err != nil || form.Picture.Address == "" {
		return "", false
	}
	target, err := url.Parse(address)
	return address, err == nil && (target.Scheme == "http" || target.Scheme == "https")
}

// pictureType knows a picture by its own first bytes, and reads only its size. None of these
// kinds can run anything in a browser.
func pictureType(data []byte) (string, bool) {
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width < 1 || size.Height < 1 || size.Width > maxPictureSide || size.Height > maxPictureSide {
		return "", false
	}
	return "image/" + format, true
}

// keepForm is what comes back with the answer. The name, the password, and a code are never in
// it: Bloom has them, and puts them in when the answer is there.
func (c *Client) keepForm(ctx context.Context, run definition.Run, form definition.Form, page string) ([]byte, error) {
	values, err := c.site.LoginValues(ctx, run)
	if err != nil {
		return nil, err
	}
	holds := func(text string) bool { return c.guard.HoldsSecret(text) || holdsValue(text, values) }
	form.Fields = slices.DeleteFunc(slices.Clone(form.Fields), func(field definition.FormField) bool {
		return field.Name == form.Picture.Field || slices.Contains(form.Names, field.Name) || holds(field.Name) || holds(field.Value)
	})
	cookies, _ := c.cookies.Kept()
	kept := keptForm{Page: page, Form: form, Cookies: slices.DeleteFunc(cookies, func(cookie outbound.Cookie) bool { return holdsValue(cookie.Value, values) })}
	text, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	if len(text) > maxKeptForm || holds(page) || holds(form.Base) || holds(form.Action) {
		return nil, reply.Failure("login", core.IndexerNoLoginForm)
	}
	return text, nil
}

// holdsValue finds a value of the login as it is, or as an address or a form has it.
func holdsValue(text string, values []string) bool {
	texts := []string{text}
	if plain, err := url.QueryUnescape(text); err == nil {
		texts = append(texts, plain)
	}
	return slices.ContainsFunc(texts, func(one string) bool {
		return slices.ContainsFunc(values, func(value string) bool {
			return one == value || len(value) >= shortestPart && strings.Contains(one, value)
		})
	})
}
