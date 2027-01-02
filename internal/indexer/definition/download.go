package definition

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// DownloadRun returns the values for everything that leads to the file of a result. link is
// the whole address that the search gave for it.
func (s Site) DownloadRun(link string, now time.Time) (Run, error) {
	address, err := url.Parse(link)
	if err != nil {
		return Run{}, fmt.Errorf("link of a result: %w", core.ErrInvalidArgument) // Without the link, which can have a key.
	}
	run := Run{Now: now, Values: s.values(core.IndexerQuery{Mode: core.IndexerSearchText}), Encoding: s.Definition.Charset, Budget: NewBudget(maxOutputBytes)}
	run.Values["DownloadUri.AbsoluteUri"] = address.String()
	run.Values["DownloadUri.AbsolutePath"] = address.EscapedPath()
	run.Values["DownloadUri.PathAndQuery"] = address.RequestURI()
	for name, values := range address.Query() {
		run.Values["DownloadUri.Query."+name] = values[0]
	}
	return run, nil
}

// DownloadHeader returns the headers for the page of a result and for its file. Those of the
// download stand in place of the ones of a search.
func (s Site) DownloadHeader(ctx context.Context, run Run) (http.Header, error) {
	if s.Definition.Download == nil || len(s.Definition.Download.Headers) == 0 {
		return s.header(ctx, run)
	}
	return s.headerFrom(ctx, run, s.Definition.Download.Headers)
}

// forBefore is for the path of the call before a download. That can be the whole link of the
// result, so its signs stay as they are. A single value of the query is decoded in run, so it is
// encoded again.
func (r Run) forBefore() Run {
	r.Values = maps.Clone(r.Values)
	for name, value := range r.Values {
		if strings.HasPrefix(name, "DownloadUri.Query.") {
			r.Values[name] = strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
		}
	}
	return r
}

// BeforeRequest is the one that the site wants before the download, such as a "thank you".
// It returns false when there is none, and for one that signs in again: Bloom has a session, and
// a password goes out only within its own limits.
func (s Site) BeforeRequest(ctx context.Context, run Run) (Request, bool, error) {
	if s.Definition.Download == nil || s.Definition.Download.Before == nil {
		return Request{}, false, nil
	}
	before := s.Definition.Download.Before
	if s.sendsLogin(before.Path, before.Inputs) {
		return Request{}, false, nil
	}
	address, err := run.forBefore().Fill(ctx, before.Path)
	if err != nil {
		return Request{}, false, fmt.Errorf("path before the download: %w", err)
	}
	inputs, err := s.inputs(ctx, run, Path{Inputs: before.Inputs, OwnInputsOnly: true})
	if err != nil {
		return Request{}, false, err
	}
	request, err := s.assemble(address, before.Method, inputs)
	if err != nil {
		return Request{}, false, err
	}
	request.Header, err = s.DownloadHeader(ctx, run)
	return request, true, err
}

// FileLinks is what the page of a result says about its file.
type FileLinks struct {
	// Links are the candidates, in the order of the definition. They are as the page has them,
	// so they can be relative.
	Links []string
	// InfoHash and Title make a magnet link when there is no file.
	InfoHash, Title string
}

// ReadFileLinks finds the way to the file in a page. It finds nothing in a page that says
// something else.
func (r *Reader) ReadFileLinks(ctx context.Context, d *Definition, run Run, page []byte) (links FileLinks, err error) {
	err = r.onPage(ctx, d, run, page, func(ctx context.Context, reader *answerReader, root xmlElement) error {
		var readErr error
		if hash := d.Download.InfoHash; hash != nil {
			if links.InfoHash, readErr = reader.field(ctx, root, hash.Hash); readErr != nil {
				return readErr
			}
			links.Title, readErr = reader.field(ctx, root, hash.Title)
			return readErr
		}
		for _, block := range d.Download.Selectors {
			link, readErr := reader.field(ctx, root, block)
			if readErr != nil {
				return readErr
			}
			if link = strings.TrimSpace(link); link != "" {
				links.Links = append(links.Links, link)
			}
		}
		return nil
	})
	return links, err
}

// sendsLogin tells that a request has a secret of a login with a name and a password.
func (s Site) sendsLogin(path Template, inputs []Input) bool {
	if !s.SignsIn() {
		return false
	}
	return slices.ContainsFunc(s.Definition.Settings, func(setting Setting) bool {
		return setting.Secret() && (path.uses(setting.Name) || slices.ContainsFunc(inputs, func(input Input) bool { return input.Value.uses(setting.Name) }))
	})
}

// uses tells that a template has the value of this setting in it.
func (t Template) uses(setting string) bool {
	return regexp.MustCompile(`\.Config\.` + regexp.QuoteMeta(setting) + `\b`).MatchString(t.Source)
}
