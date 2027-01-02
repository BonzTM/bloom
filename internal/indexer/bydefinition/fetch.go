package bydefinition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	fetchOperation = "fetch"
	// maxFetchCalls is for one file: the call before, the page of the result, and the file. A
	// redirect belongs to its call, as for every site: it neither counts nor needs a gap.
	maxFetchCalls = 3
	// maxPageBytes limits the page of one result.
	maxPageBytes = 1 << 20
)

// Fetch gets the file behind the link of a release. The site gets the same headers as in a
// search, because some have the key only there. At some sites the link leads to a page, which
// has the way to the file. The rules for addresses hold for each step. The caller ends all
// calls together before the turn of the site ends.
func (c *Client) Fetch(ctx context.Context, link core.SecretText) (core.IndexerFile, error) {
	if outbound.IsMagnet(link.Reveal()) {
		return reply.Magnet(fetchOperation, link)
	}
	if c.isSignedOut() {
		return core.IndexerFile{}, reply.Failure(fetchOperation, core.IndexerSignedOut)
	}
	run, err := c.site.DownloadRun(link.Reveal(), c.clock.Now())
	if err != nil {
		return core.IndexerFile{}, err
	}
	header, err := c.site.DownloadHeader(ctx, run)
	if err != nil {
		return core.IndexerFile{}, fmt.Errorf("build the fetch: %w", err)
	}
	header.Del("Accept") // It is for the answer to a search.
	c.followsLink = true
	defer func() { c.followsLink = false }()
	fetch := &fetch{Client: c, run: run, header: header}
	defer fetch.forgetPages()
	return fetch.start(ctx, link.Reveal())
}

// fetch is the way to one file.
type fetch struct {
	*Client

	run    definition.Run
	header http.Header
	calls  int
	// done gives the memory of each page back.
	done []func()
}

func (f *fetch) forgetPages() {
	for _, done := range f.done {
		done()
	}
	f.done = nil
}

func (f *fetch) start(ctx context.Context, link string) (core.IndexerFile, error) {
	download := f.site.Definition.Download
	if download == nil {
		return f.file(ctx, link)
	}
	page, err := f.before(ctx, link)
	if err != nil {
		return core.IndexerFile{}, err
	}
	hasHash := download.InfoHash != nil && download.InfoHash.FromBefore && page.Body != nil
	if !hasHash {
		f.forgetPages() // The next answer can need that memory.
	}
	if download.InfoHash == nil && len(download.Selectors) == 0 {
		return f.file(ctx, link)
	}
	if !hasHash {
		if page, err = f.page(ctx, definition.Request{Method: http.MethodGet, URL: link, Header: f.header}); err != nil {
			return core.IndexerFile{}, err
		}
	}
	if page.Magnet != (core.SecretText{}) {
		return reply.Magnet(fetchOperation, page.Magnet)
	}
	found, err := f.reader.ReadFileLinks(ctx, f.site.Definition, f.run, page.Body)
	f.forgetPages() // The file can need a lot of it.
	if err != nil {
		if ctx.Err() != nil {
			return core.IndexerFile{}, context.Cause(ctx)
		}
		failed := reply.Failure(fetchOperation, kindOfReading(err))
		if failed.Kind == core.IndexerTooLarge {
			return core.IndexerFile{}, noWay()
		}
		if failed.Kind == core.IndexerTimeout {
			failed.Reason = core.IndexerSlowPage
		}
		return core.IndexerFile{}, failed
	}
	if download.InfoHash != nil {
		return f.magnetOf(found)
	}
	return f.firstFile(ctx, page, found.Links)
}

// before makes the call that the site wants first, such as a "thank you". Its answer matters
// only when the hash is in it: a site can send a browser on to another page after it, or
// refuse a second one for the same result. But when the site refuses the account, or every
// call for now, the way ends here.
//
// Once answered, it is not made again for the same result: a "thank you" can count at the site.
// Only a hash in its answer needs it again.
func (f *fetch) before(ctx context.Context, link string) (outbound.Response, error) {
	hash := f.site.Definition.Download.InfoHash
	if f.answeredBefore == link && (hash == nil || !hash.FromBefore) {
		return outbound.Response{}, nil
	}
	answer, err := f.askBefore(ctx)
	if err == nil {
		f.answeredBefore = link
	}
	return answer, err
}

func (f *fetch) askBefore(ctx context.Context) (outbound.Response, error) {
	request, ok, err := f.site.BeforeRequest(ctx, f.run)
	if err != nil {
		return outbound.Response{}, fmt.Errorf("build the call before the download: %w", err)
	}
	if !ok {
		return outbound.Response{}, nil
	}
	request.Header.Del("Accept")
	answer, err := f.get(ctx, request)
	if refused, found := errors.AsType[*outbound.Error](err); found && refused.Reason == outbound.RefusedRedirects && refused.Arrived {
		return outbound.Response{}, nil
	}
	if err != nil {
		return outbound.Response{}, f.guardFailure(err)
	}
	kind := reply.FileKind(answer.Status)
	switch {
	case kind == "":
		return answer, nil
	case answer.Status == http.StatusUnauthorized && answer.IsFrom(f.site.Address) || kind == core.IndexerLimited || kind == core.IndexerUnavailable:
		return outbound.Response{}, f.failure(fetchOperation, kind, answer)
	}
	return outbound.Response{}, nil
}

// next keeps the gap between two calls for one file, and ends a way without an end.
func (f *fetch) next(ctx context.Context) error {
	if f.calls++; f.calls == 1 {
		return nil
	}
	return f.pause(ctx)
}

// get makes a call for a page on the way, which stays in memory until forgetPages.
func (f *fetch) get(ctx context.Context, request definition.Request) (outbound.Response, error) {
	if err := f.next(ctx); err != nil {
		return outbound.Response{}, err
	}
	response, done, err := f.receive(ctx, request, maxPageBytes)
	f.done = append(f.done, done)
	return response, err
}

// guardFailure also takes the end of a pause, which is no error of the site. A page that is
// too large is no file that is: that kind is for the file itself.
func (*fetch) guardFailure(err error) error {
	refused, ok := errors.AsType[*outbound.Error](err)
	switch {
	case !ok:
		return err
	case refused.Reason == outbound.FailedTooLarge:
		return noWay()
	}
	return reply.GuardFailure(fetchOperation, refused)
}

// page gets the page of a result. It can lead to a magnet link itself.
func (f *fetch) page(ctx context.Context, request definition.Request) (outbound.Response, error) {
	response, err := f.get(ctx, request)
	if err != nil {
		return outbound.Response{}, f.guardFailure(err)
	}
	if kind := reply.FileKind(response.Status); kind != "" && response.Magnet == (core.SecretText{}) {
		return outbound.Response{}, f.refusal(ctx, kind, response)
	}
	return response, nil
}

// magnetOf makes a link of the hash. A private site wants only its own tracker in a torrent,
// so there a hash is no way to the file.
func (f *fetch) magnetOf(found definition.FileLinks) (core.IndexerFile, error) {
	link := reply.MagnetFor(found.InfoHash, found.Title)
	if link == "" || f.site.Definition.Type == "private" {
		return core.IndexerFile{}, noWay()
	}
	return reply.Magnet(fetchOperation, core.NewSecretText(link))
}

func noWay() error {
	failed := reply.Failure(fetchOperation, core.IndexerMalformed)
	failed.Reason = "no_link_to_the_file"
	return failed
}

// firstFile tries the links of a page in their order. The next one is for a link that is dead
// or leads to something else. A magnet link needs no call. The file is only gone when no link
// failed for another reason, because that is final.
func (f *fetch) firstFile(ctx context.Context, page outbound.Response, links []string) (core.IndexerFile, error) {
	result := noWay()
	tried := false
	for _, link := range links {
		address := whole(page.Address.Reveal(), link)
		if address == "" || f.calls == maxFetchCalls && !outbound.IsMagnet(address) {
			continue
		}
		file, err := f.file(ctx, address)
		if err == nil || !isOfOneLink(err) {
			return file, err
		}
		if !tried || isGone(result) {
			result, tried = err, true
		}
	}
	return core.IndexerFile{}, result
}

// isOfOneLink tells a failure that says something about one link only, so that another one can
// have the file. Every other kind is about the account or the whole site, also a new one.
func isOfOneLink(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	if !ok {
		return false // Such as the end of the time.
	}
	switch failed.Kind {
	case core.IndexerGone, core.IndexerRejected, core.IndexerMalformed, core.IndexerTooLarge, core.IndexerBlocked,
		core.IndexerUnavailable, core.IndexerTimeout:
		return true
	default:
		return false
	}
}

func isGone(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	return ok && failed.Kind == core.IndexerGone
}

// file gets the file itself.
func (f *fetch) file(ctx context.Context, link string) (core.IndexerFile, error) {
	if outbound.IsMagnet(link) {
		return reply.Magnet(fetchOperation, core.NewSecretText(link))
	}
	if err := f.next(ctx); err != nil {
		return core.IndexerFile{}, err
	}
	var response outbound.Response
	var err error
	if download := f.site.Definition.Download; download != nil && strings.EqualFold(download.Method, http.MethodPost) {
		response, err = f.post(ctx, outbound.Post{URL: link, Header: f.header, ContentType: formType, MaxBytes: outbound.MaxFileBytes, Receive: outbound.ReceiveFile})
	} else {
		response, err = f.Client.get(ctx, outbound.Request{URL: link, Header: f.header, MaxBytes: outbound.MaxFileBytes, Receive: outbound.ReceiveFile, Uncompressed: true})
	}
	if err != nil {
		return core.IndexerFile{}, reply.GuardFailure(fetchOperation, err)
	}
	if kind := reply.FileKind(response.Status); kind != "" && response.Magnet == (core.SecretText{}) {
		return core.IndexerFile{}, f.refusal(ctx, kind, response)
	}
	file, err := reply.File(fetchOperation, core.IndexerTorznab, response)
	if err != nil && f.refuses(ctx, f.run, response) {
		err = f.failure(fetchOperation, core.IndexerUnauthorized, response)
	}
	return file, err
}

// refusal says why an answer with a bad status is no file.
func (f *fetch) refusal(ctx context.Context, kind core.IndexerErrorKind, response outbound.Response) error {
	if f.refuses(ctx, f.run, response) {
		kind = core.IndexerUnauthorized
	}
	return f.failure(fetchOperation, f.judged(kind, response), response)
}
