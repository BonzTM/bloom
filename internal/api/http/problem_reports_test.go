package http

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/report"
)

const (
	problemPath = "/api/v1/problem-reports"
	problemText = "The dialogue is two seconds late"
)

func newTestProblemReports(h *authorityHarness) *report.Service {
	h.t.Helper()
	store, err := db.NewProblemReportStore(h.pool, config.DriverSQLite)
	h.must(err)
	service, err := report.NewService(store, h.clock)
	h.must(err)
	return service
}

// addMovie puts one movie into the library.
func (h *authorityHarness) addMovie(tmdbID int64, name string) {
	h.t.Helper()
	store, err := db.NewLibraryCatalogStore(h.pool, config.DriverSQLite)
	h.must(err)
	now := h.clock.Now()
	_, err = store.RequestLibrarySync(h.t.Context(), authorityServerID)
	h.must(err)
	sync, err := store.ClaimLibrarySync(h.t.Context(), core.LibrarySyncLease{Token: "lease", ExpiresAt: now.Add(time.Minute)}, now, now)
	h.must(err)
	sync, err = store.CommitLibrarySyncPage(h.t.Context(), sync, []core.LibraryItem{{
		MediaServerID: authorityServerID, ItemID: "movie-item", LibraryID: "library", ItemType: "Movie", Name: name,
		TMDBID: tmdbID, FirstSeenAt: now, LastSeenAt: now, UpdatedAt: now,
	}}, "", now)
	h.must(err)
	_, err = store.FinishLibrarySync(h.t.Context(), sync, now)
	h.must(err)
}

func problemRequest() createProblemReportRequest {
	return createProblemReportRequest{Kind: core.MediaKindMovie, ProviderID: "949", Problem: core.ProblemAudio, Text: problemText}
}

// problemHarness has an owner, who handles reports, and two members.
func problemHarness(t *testing.T) (h *authorityHarness, owner, mia, leo *http.Cookie) {
	t.Helper()
	h = newAuthorityHarness(t)
	h.addMovie(949, "Heat")
	h.addAccount("owner", "owner")
	h.addAccount("mia", "member")
	h.addAccount("leo", "member")
	return h, h.login("owner"), h.login("mia"), h.login("leo")
}

func TestAC6ReportCommentResolveAndReopen(t *testing.T) {
	h, owner, mia, _ := problemHarness(t)
	created := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, problemPath, problemRequest(), mia), http.StatusCreated, ""))
	if created.Title != "Heat" || created.Text != problemText || !created.IsOwn || created.ResolvedAt != nil {
		t.Fatalf("created = %+v", created)
	}
	path := problemPath + "/" + created.ID
	list := decodeBody[problemReportsResponse](t, h.want(h.call(http.MethodGet, problemPath, nil, owner), http.StatusOK, ""))
	if len(list.Items) != 1 || list.Items[0].ReporterUsername != "mia" || list.Items[0].IsOwn {
		t.Fatalf("list of the handler = %+v", list)
	}
	h.want(h.call(http.MethodPost, path+"/comments", problemCommentRequest{"Which track?"}, owner), http.StatusCreated, "")
	h.clock.Advance(time.Second)
	detail := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, path+"/comments", problemCommentRequest{"English"}, mia), http.StatusCreated, ""))
	if len(detail.Comments) != 2 || detail.Comments[0].AuthorUsername != "owner" || detail.Comments[0].IsOwn || !detail.Comments[1].IsOwn {
		t.Fatalf("comments = %+v", detail.Comments)
	}
	h.want(h.call(http.MethodPost, path+"/resolve", nil, mia), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPost, path+"/resolve", nil, owner), http.StatusOK, "")
	if got := decodeBody[problemReportDetailResponse](t, h.call(http.MethodGet, path, nil, mia)); got.ResolvedAt == nil {
		t.Fatal("the reporter does not see the resolution")
	}
	if open := decodeBody[problemReportsResponse](t, h.call(http.MethodGet, problemPath, nil, mia)); len(open.Items) != 0 {
		t.Fatalf("open reports = %+v", open.Items)
	}
	if all := decodeBody[problemReportsResponse](t, h.call(http.MethodGet, problemPath+"?state=all", nil, mia)); len(all.Items) != 1 {
		t.Fatalf("all reports = %+v", all.Items)
	}
	h.want(h.call(http.MethodPost, path+"/reopen", nil, mia), http.StatusForbidden, codeForbidden)
	reopened := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, path+"/reopen", nil, owner), http.StatusOK, ""))
	if reopened.ResolvedAt != nil {
		t.Fatal("the report is not open again")
	}
	h.findAudit("problem_report.resolve")
	h.assertNoSecrets(problemText, "Which track?")
}

func TestAC7AnotherPersonGetsNotFoundAndChangesNothing(t *testing.T) {
	h, owner, mia, leo := problemHarness(t)
	created := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, problemPath, problemRequest(), mia), http.StatusCreated, ""))
	path := problemPath + "/" + created.ID
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, path, nil},
		{http.MethodPost, path + "/comments", problemCommentRequest{"me too"}},
		{http.MethodPost, path + "/resolve", nil},
		{http.MethodPost, path + "/reopen", nil},
		// A report that does not exist gets the same answer.
		{http.MethodGet, problemPath + "/" + authorityServerID, nil},
	} {
		answer := h.want(h.call(call.method, call.path, call.body, leo), http.StatusNotFound, codeNotFound)
		if strings.Contains(answer.Body.String(), "Heat") || strings.Contains(answer.Body.String(), "mia") {
			t.Errorf("%s %s says too much: %s", call.method, call.path, answer.Body)
		}
	}
	if list := decodeBody[problemReportsResponse](t, h.call(http.MethodGet, problemPath+"?state=all", nil, leo)); len(list.Items) != 0 {
		t.Fatalf("list of another person = %+v", list.Items)
	}
	// The same problem: leo is told that it is open, and nothing else.
	known := h.want(h.call(http.MethodPost, problemPath, problemRequest(), leo), http.StatusConflict, codeProblemAlreadyReported)
	if strings.Contains(known.Body.String(), "mia") || strings.Contains(known.Body.String(), problemText) || strings.Contains(known.Body.String(), created.ID) {
		t.Errorf("the answer names the other report: %s", known.Body)
	}
	got := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodGet, path, nil, owner), http.StatusOK, ""))
	if got.ResolvedAt != nil || len(got.Comments) != 0 {
		t.Fatalf("report after refused changes = %+v", got)
	}
}

func TestAC13ProblemReportsNeedAPermission(t *testing.T) {
	h, owner, mia, _ := problemHarness(t)
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "kiosk", Permissions: []core.Permission{core.PermissionStatsReadOwn},
	}, owner), http.StatusCreated, "")
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "support", Permissions: []core.Permission{core.PermissionReportsManage},
	}, owner), http.StatusCreated, "")
	h.addAccount("kiosk", "kiosk")
	h.addAccount("sam", "support")
	created := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, problemPath, problemRequest(), mia), http.StatusCreated, ""))
	path, kiosk, sam := problemPath+"/"+created.ID, h.login("kiosk"), h.login("sam")
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, problemPath, problemRequest()},
		{http.MethodGet, problemPath, nil},
		{http.MethodGet, path, nil},
		{http.MethodPost, path + "/comments", problemCommentRequest{"hello"}},
		{http.MethodPost, path + "/resolve", nil},
		{http.MethodPost, path + "/reopen", nil},
	} {
		h.want(h.call(call.method, call.path, call.body, kiosk), http.StatusForbidden, codeForbidden)
	}
	h.want(h.call(http.MethodPost, problemPath, problemRequest(), sam), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPost, path+"/resolve", nil, sam), http.StatusOK, "")
}

// A day later the reporter still cannot write, so the answer must not say that.
func TestAC6FullReportHasItsOwnAnswer(t *testing.T) {
	h, owner, mia, _ := problemHarness(t)
	created := decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, problemPath, problemRequest(), mia), http.StatusCreated, ""))
	path := problemPath + "/" + created.ID
	comment := func(cookie *http.Cookie, status int, code string) problemReportDetailResponse {
		t.Helper()
		h.clock.Advance(time.Second)
		return decodeBody[problemReportDetailResponse](t, h.want(h.call(http.MethodPost, path+"/comments", problemCommentRequest{"Still"}, cookie), status, code))
	}
	for range core.MaxProblemCommentsPerDay {
		comment(mia, http.StatusCreated, "")
	}
	comment(mia, http.StatusUnprocessableEntity, codeProblemReportLimit)
	for range core.MaxProblemCommentsPerDay {
		comment(owner, http.StatusCreated, "")
	}
	for range 2 {
		h.clock.Advance(25 * time.Hour)
		owner, mia = h.login("owner"), h.login("mia")
		comment(mia, http.StatusConflict, codeProblemReportFull)
	}
	if full := decodeBody[problemReportDetailResponse](t, h.call(http.MethodGet, path, nil, mia)); full.CanComment {
		t.Error("the reporter of a full report may still comment")
	}
	answered := comment(owner, http.StatusCreated, "")
	if !answered.CanComment || answered.CommentCount != 201 || len(answered.Comments) != core.MaxProblemReportComments {
		t.Errorf("answer of a handler = %d of %d comments, can comment = %t", len(answered.Comments), answered.CommentCount, answered.CanComment)
	}
}

func TestProblemReportInputIsChecked(t *testing.T) {
	h, _, mia, _ := problemHarness(t)
	for name, change := range map[string]func(*createProblemReportRequest){
		"no text":            func(r *createProblemReportRequest) { r.Text = " \n " },
		"long text":          func(r *createProblemReportRequest) { r.Text = strings.Repeat("é", core.MaxProblemReportTextRunes+1) },
		"unknown problem":    func(r *createProblemReportRequest) { r.Problem = "smell" },
		"season of a movie":  func(r *createProblemReportRequest) { r.Season = new(1) },
		"not in the library": func(r *createProblemReportRequest) { r.ProviderID = "950" },
		"bad title":          func(r *createProblemReportRequest) { r.ProviderID = "heat" },
	} {
		request := problemRequest()
		change(&request)
		if answer := h.call(http.MethodPost, problemPath, request, mia); answer.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d: %s", name, answer.Code, answer.Body)
		}
	}
	for _, query := range []string{"?state=closed", "?cursor=x", "?page_size=0"} {
		h.want(h.call(http.MethodGet, problemPath+query, nil, mia), http.StatusUnprocessableEntity, codeValidationFailed)
	}
	request := problemRequest()
	request.Text = strings.Repeat("é", core.MaxProblemReportTextRunes)
	h.want(h.call(http.MethodPost, problemPath, request, mia), http.StatusCreated, "")
}
