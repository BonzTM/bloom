package definition

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// Site is a definition with what the operator chose for it.
type Site struct {
	Definition *Definition
	// Address is one of the links of the definition, or another one of the same site.
	Address string
	// Settings has the entered values by name. A checkbox that is on has "True".
	Settings map[string]string
	// SecretNames are settings that stay credentials, also when this definition says less.
	SecretNames []string
}

// Request is one request of a search. Its address and its parts can hold a credential.
type Request struct {
	// Path says how to read the answer.
	Path   Path
	Method string
	URL    string
	Header http.Header
	// Form is the body of a POST.
	Form []byte
}

// modeNames are the kinds of search in a definition.
var modeNames = map[core.IndexerSearchMode]string{
	core.IndexerSearchText: "search", core.IndexerSearchSeries: "tv-search", core.IndexerSearchMovie: "movie-search",
}

// torznabNames are the same kinds as a template sees them.
var torznabNames = map[core.IndexerSearchMode]string{
	core.IndexerSearchText: "search", core.IndexerSearchSeries: "tvsearch", core.IndexerSearchMovie: "movie",
}

// Offers says what the site can search for.
func (d *Definition) Offers() core.IndexerCapabilities {
	offered := core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{}}
	for mode, name := range modeNames {
		if parameters, ok := d.Capabilities.Modes[name]; ok {
			offered.Modes[mode] = slices.Clone(parameters)
		}
	}
	for _, category := range d.Capabilities.Categories {
		offered.Categories = append(offered.Categories, categoryNumber(category.Common))
	}
	slices.Sort(offered.Categories)
	offered.Categories = slices.Compact(offered.Categories)
	return offered
}

// Requests returns the requests of a search, and what ReadAnswer needs for their answers.
// It returns none when the site has nothing in the categories of the search.
func (s Site) Requests(ctx context.Context, query core.IndexerQuery, now time.Time) ([]Request, Run, error) {
	run := Run{Now: now, Values: s.values(query), Encoding: s.Definition.Charset, Budget: NewBudget(maxOutputBytes)}
	run.Categories = s.Categories(query.Categories)
	if len(query.Categories) > 0 && len(run.Categories) == 0 {
		return nil, run, nil
	}
	keywords, err := run.Apply(ctx, run.Values["Query.Keywords"], s.Definition.Search.KeywordsFilters)
	if err != nil {
		return nil, run, fmt.Errorf("keywords: %w", err)
	}
	run.Values["Keywords"] = strings.TrimSpace(keywords)
	var requests []Request
	for _, path := range s.Definition.Search.Paths {
		if !path.serves(run.Categories) {
			continue
		}
		request, err := s.request(ctx, run, path)
		if err != nil {
			return nil, run, err
		}
		requests = append(requests, request)
	}
	return requests, run, nil
}

// serves reports whether a path is for one of these categories. "!" as the first one
// means every other category.
func (p Path) serves(categories []string) bool {
	if len(p.Categories) == 0 || len(categories) == 0 {
		return true
	}
	listed, others := p.Categories, p.Categories[0] == "!"
	return slices.ContainsFunc(categories, func(id string) bool { return slices.Contains(listed, id) != others })
}

// Categories finds the ones of the site for common numbers. Every number of a kind, such as
// 2000 or 2040, means all of its categories: Bloom knows no more about them.
func (s Site) Categories(numbers []int) []string {
	var ids []string
	for _, category := range s.Definition.Capabilities.Categories {
		number := categoryNumber(category.Common)
		wanted := slices.ContainsFunc(numbers, func(asked int) bool {
			return asked/1000 == number/1000
		})
		if (wanted || len(numbers) == 0 && category.Default) && !slices.Contains(ids, category.ID) {
			ids = append(ids, category.ID)
		}
	}
	return ids
}

// values are the settings and the search by their names in a template.
func (s Site) values(query core.IndexerQuery) map[string]string {
	values := map[string]string{"Config.sitelink": strings.TrimRight(s.Address, "/") + "/"}
	for _, setting := range s.Definition.Settings {
		entered := s.entered(setting)
		if setting.Type == "checkbox" {
			entered = truth(strings.EqualFold(entered, "true"))
		}
		values["Config."+setting.Name] = entered
	}
	maps.Copy(values, s.searchValues(query))
	return values
}

// entered is the value of a setting. Only an operator who never saw it has its default.
func (s Site) entered(setting Setting) string {
	if value, ok := s.Settings[setting.Name]; ok {
		return value
	}
	return setting.Default
}

func (s Site) searchValues(query core.IndexerQuery) map[string]string {
	mode := query.Mode
	offered, ok := s.Definition.Capabilities.Modes[modeNames[mode]]
	if !ok {
		mode, offered = core.IndexerSearchText, []string{"q"}
	}
	// A site gets only what it can search for.
	only := func(parameter, value string) string {
		if !slices.Contains(offered, parameter) {
			return ""
		}
		return value
	}
	season := ""
	if query.Season != nil {
		season = strconv.Itoa(*query.Season)
	}
	imdb := only("imdbid", query.IMDbID)
	values := map[string]string{
		"Query.Type": torznabNames[mode], "Query.Q": query.Text, "Query.Season": only("season", season), "Query.Ep": only("ep", query.Episode),
		"Query.Episode": episodeText(query), "Query.IMDBID": imdb, "Query.IMDBIDShort": strings.TrimPrefix(imdb, "tt"),
		"Query.TMDBID": only("tmdbid", query.TMDBID), "Query.TVDBID": only("tvdbid", query.TVDBID), "Query.Limit": strconv.Itoa(maxResults),
		"Query.Keywords": strings.TrimSpace(query.Text + " " + episodeText(query)),
		"Query.IsSearch": truth(mode == core.IndexerSearchText), "Query.IsTVSearch": truth(mode == core.IndexerSearchSeries), "Query.IsMovieSearch": truth(mode == core.IndexerSearchMovie),
	}
	byID := false
	for name, parameter := range map[string]string{"IsImdbQuery": "IMDBID", "IsTmdbQuery": "TMDBID", "IsTvdbQuery": "TVDBID"} {
		found := values["Query."+parameter] != ""
		values["Query."+name], byID = truth(found), byID || found
	}
	values["Query.IsIdSearch"] = truth(byID || values["Query.Episode"] != "")
	values["Query.IsRssSearch"] = truth(query.Text == "" && values["Query.IsIdSearch"] == "")
	return values
}

func truth(value bool) string {
	if value {
		return "True"
	}
	return ""
}

// episodeText is how the name of a release has the episode: S01E02, S01, or 2026.12.31 for
// a daily show, whose season is the year and whose episode is the day.
func episodeText(query core.IndexerQuery) string {
	if query.Season == nil {
		return ""
	}
	if month, day, daily := strings.Cut(query.Episode, "/"); daily {
		return fmt.Sprintf("%04d.%s.%s", *query.Season, month, day)
	}
	text := fmt.Sprintf("S%02d", *query.Season)
	if episode, err := strconv.Atoi(query.Episode); err == nil {
		text += fmt.Sprintf("E%02d", episode)
	}
	return text
}

func (s Site) request(ctx context.Context, run Run, path Path) (Request, error) {
	address, err := run.forAddress().Fill(ctx, path.Path)
	if err != nil {
		return Request{}, fmt.Errorf("path: %w", err)
	}
	method, err := run.Fill(ctx, path.Method)
	if err != nil {
		return Request{}, fmt.Errorf("method: %w", err)
	}
	inputs, err := s.inputs(ctx, run, path)
	if err != nil {
		return Request{}, err
	}
	request, err := s.assemble(address, method, inputs)
	if err != nil {
		return Request{}, err
	}
	request.Path = path
	request.Header, err = s.header(ctx, run)
	return request, err
}

// assemble puts the inputs into the address of a GET or into the body of a POST.
func (s Site) assemble(address, method, inputs string) (Request, error) {
	request := Request{Method: http.MethodGet}
	if strings.EqualFold(method, http.MethodPost) {
		request.Method, request.Form = http.MethodPost, []byte(inputs)
	} else if inputs != "" {
		separator := "?"
		if strings.Contains(address, "?") {
			separator = "&"
		}
		address += separator + inputs
	}
	var err error
	request.URL, err = s.resolve(address)
	return request, err
}

// LoginRequest is how the definition asks whether the login is right, which costs the site
// less than a search. For a cookie and a password, this is a page that looks different for a signed-in
// person. It returns false when the definition has no such request.
func (s Site) LoginRequest(ctx context.Context, now time.Time) (Request, Run, bool, error) {
	login := s.Definition.Login
	path := Path{OwnInputsOnly: true}
	switch {
	case login == nil:
	case login.Method == loginByRequest:
		path.Path, path.Inputs = login.Path, login.Inputs
	case (login.Method == loginByCookie || s.SignsIn()) && login.Test != nil:
		path.Path = login.Test.Path
	}
	if path.Path.Source == "" {
		return Request{}, Run{}, false, nil
	}
	run := Run{Now: now, Values: s.values(core.IndexerQuery{Mode: core.IndexerSearchText}), Encoding: s.Definition.Charset, Budget: NewBudget(maxOutputBytes)}
	request, err := s.request(ctx, run, path)
	if err == nil {
		err = fillHeaders(ctx, run, login.Headers, request.Header)
	}
	return request, run, true, err
}

func (s Site) header(ctx context.Context, run Run) (http.Header, error) {
	return s.headerFrom(ctx, run, s.Definition.Search.Headers)
}

// headerFrom also has the cookie.
func (s Site) headerFrom(ctx context.Context, run Run, from []Input) (http.Header, error) {
	headers := http.Header{}
	if err := fillHeaders(ctx, run, from, headers); err != nil {
		return headers, err
	}
	if input, ok := s.Definition.cookieInput(); ok {
		cookie, err := run.Fill(ctx, input.Value)
		if err != nil {
			return headers, fmt.Errorf("cookie: %w", err)
		}
		if cookie = plainCookie(cookie); cookie != "" {
			headers.Set("Cookie", cookie)
		}
	}
	return headers, nil
}

// loginByCookie is a login with the cookie of a browser, which goes along with each request.
const loginByCookie = "cookie"

func (d *Definition) cookieInput() (Input, bool) {
	if d.Login == nil || d.Login.Method != loginByCookie {
		return Input{}, false
	}
	index := slices.IndexFunc(d.Login.Inputs, func(input Input) bool { return strings.EqualFold(input.Name, "cookie") })
	if index < 0 {
		return Input{}, false
	}
	return d.Login.Inputs[index], true
}

// plainCookie takes away the name of the header, which a person easily copies too.
func plainCookie(text string) string {
	text = strings.TrimSpace(text)
	if name, rest, found := strings.Cut(text, ":"); found && strings.EqualFold(name, "cookie") {
		return strings.TrimSpace(rest)
	}
	return text
}

// ByCookie reports whether the site knows the account by the cookie of a browser.
func (s Site) ByCookie() bool {
	_, ok := s.Definition.cookieInput()
	return ok
}

// PastedCookies are what the operator copied from a browser.
func (s Site) PastedCookies(ctx context.Context, now time.Time) ([]outbound.Cookie, error) {
	input, ok := s.Definition.cookieInput()
	if !ok {
		return nil, nil
	}
	run := Run{Now: now, Values: s.values(core.IndexerQuery{Mode: core.IndexerSearchText}), Encoding: s.Definition.Charset, Budget: NewBudget(maxOutputBytes)}
	text, err := run.Fill(ctx, input.Value)
	if err != nil {
		return nil, fmt.Errorf("cookie: %w", err)
	}
	return outbound.PastedCookies(plainCookie(text)), nil
}

func fillHeaders(ctx context.Context, run Run, from []Input, into http.Header) error {
	for _, header := range from {
		value, err := run.Fill(ctx, header.Value)
		if err != nil {
			return fmt.Errorf("header %s: %w", header.Name, err)
		}
		if value != "" {
			into.Set(header.Name, value)
		}
	}
	return nil
}

// resolve returns the whole address. An error must not have it, because it can hold a key.
func (s Site) resolve(address string) (string, error) {
	base, err := url.Parse(strings.TrimRight(s.Address, "/") + "/")
	if err != nil {
		return "", fmt.Errorf("address of the site: %w", core.ErrInvalidArgument)
	}
	reference, err := url.Parse(address)
	if err != nil {
		return "", fmt.Errorf("address of the search: %w", core.ErrInvalidArgument)
	}
	return base.ResolveReference(reference).String(), nil
}

// inputs writes the query of a GET or the body of a POST, in the order of the file. The
// input $raw has names and signs of its own, so only the values in it are encoded.
func (s Site) inputs(ctx context.Context, run Run, path Path) (string, error) {
	search := s.Definition.Search
	inputs := path.Inputs
	if !path.OwnInputsOnly {
		inputs = slices.Concat(search.Inputs, path.Inputs)
	}
	var parts []string
	for _, input := range inputs {
		if input.Name == "$raw" {
			raw, err := run.forAddress().Fill(ctx, input.Value)
			if err != nil {
				return "", fmt.Errorf("input $raw: %w", err)
			}
			if raw = strings.Trim(raw, "&"); raw != "" {
				parts = append(parts, raw)
			}
			continue
		}
		value, err := run.Fill(ctx, input.Value)
		if err != nil {
			return "", fmt.Errorf("input %s: %w", input.Name, err)
		}
		if value == "" && !search.AllowEmptyInputs && !path.KeepsEmpty {
			continue
		}
		if value, err = run.changeURL("urlencode", value); err != nil {
			return "", fmt.Errorf("input %s: %w", input.Name, err)
		}
		parts = append(parts, url.QueryEscape(input.Name)+"="+value)
	}
	return strings.Join(parts, "&"), nil
}

// forAddress returns the same run with each value encoded as it is written into a text. A
// space becomes %20, which is right in a path and in a query.
func (r Run) forAddress() Run {
	r.escape = func(value string) (string, error) {
		encoded, err := r.changeURL("urlencode", value)
		return strings.ReplaceAll(encoded, "+", "%20"), err
	}
	return r
}

// secretName finds the settings that are credentials. The files give most of them the type
// of an ordinary text.
var secretName = regexp.MustCompile(`(?i)key|pass|cookie|token|secret|2fa|^pin$`)

// Secret reports whether the value of a setting is a credential.
func (s Setting) Secret() bool {
	return s.Type == "password" || s.Type == "text" && secretName.MatchString(s.Name)
}

// oneTimeName finds the codes of an app. A PIN or a token for the same purpose lasts.
var oneTimeName = regexp.MustCompile(`(?i)^2fa_?code$`)

// OneTime reports whether the value of a setting works only once.
func (s Setting) OneTime() bool { return s.Secret() && oneTimeName.MatchString(s.Name) }

// WithOtherSecrets is the site for somebody with other credentials, in which each sign is another
// one. What both sites have in common depends on no credential.
func (s Site) WithOtherSecrets() Site {
	settings := map[string]string{}
	maps.Copy(settings, s.Settings)
	for _, setting := range s.Definition.Settings {
		if setting.Secret() || slices.Contains(s.SecretNames, setting.Name) {
			settings[setting.Name] = strings.Map(func(sign rune) rune { return sign ^ 1 }, s.entered(setting))
		}
	}
	s.Settings = settings
	return s
}

// Secrets returns the credentials. A call to another host must not have them.
func (s Site) Secrets() []core.SecretText {
	var secrets []core.SecretText
	for _, setting := range s.Definition.Settings {
		entered := s.entered(setting)
		if entered != "" && (setting.Secret() || slices.Contains(s.SecretNames, setting.Name)) {
			secrets = append(secrets, core.NewSecretText(entered))
			if s.ByCookie() {
				for _, cookie := range outbound.PastedCookies(plainCookie(entered)) {
					secrets = append(secrets, outbound.CookieSecrets(cookie.Value)...)
				}
			}
		}
	}
	return secrets
}

const (
	// loginByRequest is a login that only needs the key in each request, and no page.
	loginByRequest = "get"
	// loginByPost sends the name and the password at once, without the page of the form.
	loginByPost = "post"
	// loginByForm gets the page of the form first. It is also the one without a name.
	loginByForm = "form"
)

func (l Login) method() string { return cmp.Or(l.Method, loginByForm) }

// noProofOfLogin is for a definition that does not say what a good sign-in looks like.
const noProofOfLogin = "Bloom cannot tell whether a sign-in at this site was good"

// Missing says what Bloom cannot do yet for a site with this definition, for an operator.
// It is empty when the site can work.
func (d *Definition) Missing() string {
	switch {
	case d.Login != nil && d.Login.Method == loginByPost && d.Login.Captcha != nil:
		return "Bloom can show a picture only for a login form"
	case d.Login != nil && d.Login.Method == loginByPost && (len(d.Login.Errors) == 0 || d.Login.Test == nil || d.Login.Test.Selector == nil):
		return noProofOfLogin
	case d.Login != nil && d.Login.method() == loginByForm && d.Login.Test != nil && d.Login.Test.Selector == nil:
		return noProofOfLogin
	case d.Search.Answer != AnswerHTML && (d.Search.Rows.After > 0 || d.Search.Rows.DateHeaders != nil):
		return "Bloom cannot read results with several rows yet"
	default:
		return ""
	}
}
