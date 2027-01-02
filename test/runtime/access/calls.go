// Package access has the access matrix of Bloom: a valid call for every route, what
// each person gets from it, and how two answers are compared.
package access

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Call is how the check calls one route. Names in braces are filled for each person.
type Call struct {
	Path  string // Empty for the one that the parameters of the route give.
	Query string
	Body  string
	// Form sends the body as a form and not as JSON.
	Form bool
	// Archive sends the body as a .zip archive.
	Archive bool
	// Elsewhere asks a second time, as the last step of a sign-in at the identity provider.
	Elsewhere bool
	// Stronger asks a second time for something that not every caller with the
	// permission of the route holds. Empty parts are as in the first call.
	Stronger *Call
}

// WithStronger returns the second call.
func (c Call) WithStronger() Call {
	second := *c.Stronger
	second.Path, second.Body = cmp.Or(second.Path, c.Path), cmp.Or(second.Body, c.Body)
	return second
}

const (
	password = "plum-orbit-lantern-46-quiet" //nolint:gosec // Fixed value for throwaway databases.
	// anotherServer is where nobody watches. Bloom can find it before the check removes it, and
	// a watch there would leave an event for a worker that comes once an hour.
	anotherServer = `{"kind":"jellyfin","name":"Another server","base_url":"{spare jellyfin}","api_key":"{jellyfin key}","allow_insecure":true}`

	quota   = `{"movie_limit":3,"movie_period_days":7,"season_limit":3,"season_period_days":7}`
	profile = `{"name":"Another profile","kinds":["movie"],"download_manager_kind":"radarr","download_manager_instance":"radarr","quality_profile":"7","root_folder":"/media","tags":["3"]}`
	role    = `{"name":"another role","permissions":["stats.read.own"]}`
	channel = `{"kind":"webhook","name":"Another channel","enabled":true,"subscriptions":["created"],"subject_template":"","body_template":"","webhook":{"url":"{webhook}/other","shared_secret":"another-stand-in-secret","allow_insecure":true,"allow_private":true}}`
	// Each of these gives stats.read.all to somebody.
	strongRole    = `{"name":"another role","permissions":["stats.read.all"]}`
	strongChannel = `{"kind":"webhook","name":"Another channel","enabled":true,"subscriptions":["playback.session_started"],"subject_template":"","body_template":"","webhook":{"url":"{webhook}/other","shared_secret":"another-stand-in-secret","allow_insecure":true,"allow_private":true}}`

	reason    = `{"reason":"Because"}`
	signIn    = `{"username":"{username}","password":"{password}"}`
	mediaUser = `{"username":"{media name}","password":"{media password}"}`
	event     = `{"event_type":"%s","enabled":false}`
)

// Calls has every route that changes something, also one without a body, and each
// route that reads and needs a query. The other routes that read need no entry here.
var Calls = map[string]Call{
	"POST /me/api-keys":                                                     {Body: `{"name":"Another key","lifetime":"30d"}`},
	"DELETE /me/api-keys/{id}":                                              {},
	"DELETE /accounts/{id}/api-keys/{key_id}":                               {},
	"GET /auth/oidc/callback":                                               {Elsewhere: true},
	"POST /accounts":                                                        {Body: `{"username":"another-person","password":"` + password + `","role_ids":["{member role}"]}`, Stronger: &Call{Body: `{"username":"another-person","password":"` + password + `","role_ids":["{strong role}"]}`}},
	"PATCH /accounts/{id}":                                                  {Body: `{"disabled":true}`},
	"DELETE /accounts/{id}":                                                 {Path: "/accounts/{removable account}"},
	"PUT /accounts/{id}/discord":                                            {Body: `{"discord_id":"20000000000000001"}`},
	"DELETE /accounts/{id}/discord":                                         {},
	"PUT /accounts/{id}/media-users/{media_server_id}":                      {Body: `{"media_user_id":"{viewer}"}`},
	"DELETE /accounts/{id}/media-users/{media_server_id}":                   {},
	"PUT /accounts/{id}/request-quota":                                      {Body: quota},
	"DELETE /accounts/{id}/request-quota":                                   {},
	"PUT /accounts/{id}/roles/{role_id}":                                    {Stronger: &Call{Path: "/accounts/{account}/roles/{strong role}"}},
	"DELETE /accounts/{id}/roles/{role_id}":                                 {Path: "/accounts/{account}/roles/{held role}", Stronger: &Call{Path: "/accounts/{account}/roles/{strong role}"}},
	"POST /auth/login":                                                      {Body: signIn},
	"POST /auth/logout":                                                     {},
	"POST /auth/media-servers/{id}/login":                                   {Body: mediaUser},
	"POST /auth/oidc/start":                                                 {Body: "return_to=%2Frequests", Form: true},
	"GET /calendar":                                                         {Query: "from={calendar day}&to={calendar day}"},
	"POST /download-managers":                                               {Body: `{"kind":"radarr","name":"Another manager","base_url":"{radarr}","api_key":"{manager key}","allow_insecure":true}`},
	"DELETE /download-managers/{id}":                                        {Path: "/download-managers/{spare manager}"},
	"GET /exports/watches":                                                  {Query: "media_server_id={server}"},
	"POST /imports":                                                         {Body: `{"media_server_id":"{server}","source":"playback_reporting"}`},
	"POST /imports/{id}/cancel":                                             {},
	"POST /invite/{code}/accept":                                            {Body: `{"username":"Newcomer","password":"` + password + `"}`},
	"POST /invites":                                                         {Body: `{"media_server_id":"{server}","label":"Another invite"}`},
	"DELETE /invites/provisioning-failures/{id}":                            {},
	"DELETE /invites/{id}":                                                  {},
	"DELETE /me/contact/discord":                                            {},
	"PUT /me/contact/email":                                                 {Body: `{"email":"another@example.test"}`},
	"DELETE /me/contact/email":                                              {},
	"POST /me/contact/email/confirm":                                        {Body: `{"code":"{email code}"}`},
	"PUT /me/contact/problem-reports":                                       {Body: `{"problem_emails":false,"problem_mentions":true}`},
	"PUT /me/followed-titles/{provider}/{provider_id}":                      {Body: `{"kinds":["series"]}`},
	"PUT /me/media-users/{media_server_id}":                                 {Body: `{"username":"{media name}","password":"{media password}","current_password":"{password}"}`},
	"DELETE /me/media-users/{media_server_id}":                              {},
	"PUT /me/notification-preferences":                                      {Body: preferences()},
	"PUT /me/password":                                                      {Body: `{"current_password":"{password}","new_password":"` + password + `"}`},
	"DELETE /me/sessions":                                                   {},
	"DELETE /me/sessions/{id}":                                              {},
	"POST /media-servers":                                                   {Body: anotherServer},
	"DELETE /media-servers/{id}":                                            {Path: "/media-servers/{spare server}"},
	"POST /media-servers/{id}/catalog/sync":                                 {},
	"PUT /media-servers/{id}/exclusions":                                    {Body: `{"excluded_media_user_ids":["{viewer}"],"excluded_library_ids":[]}`},
	"GET /media-servers/{id}/items/{item_id}/image":                         {Query: "type=Primary"},
	"POST /media-servers/{id}/probe":                                        {},
	"PUT /media-servers/{id}/public-url":                                    {Body: `{"public_url":"https://media.example.test"}`},
	"PUT /media-servers/{id}/sign-in":                                       {Body: `{"enabled":false,"match_usernames":false}`, Stronger: &Call{Body: `{"enabled":true,"match_usernames":false,"default_role_id":"{strong role}"}`}},
	"PUT /media-servers/{id}/signup-help":                                   {Body: `{"text":"Another text"}`},
	"GET /metadata/genres":                                                  {Query: "kind=movie"},
	"PUT /metadata/providers/omdb/key":                                      {Body: `{"api_key":"abcd1234"}`},
	"DELETE /metadata/providers/omdb/key":                                   {},
	"PUT /metadata/providers/tmdb/key":                                      {Body: `{"api_key":"{tmdb key}"}`},
	"DELETE /metadata/providers/tmdb/key":                                   {},
	"GET /metadata/search":                                                  {Query: "q=title"},
	"GET /metadata/watch-providers":                                         {Query: "kind=movie"},
	"POST /downloaders/clients":                                             {Body: `{"kind":"sabnzbd","name":"Another client","address":"{download clients}/sabnzbd","credential":"{client key}","category":"bloom-tv"}`},
	"POST /downloaders/clients/check":                                       {Body: `{"kind":"sabnzbd","name":"Another client","address":"{download clients}/sabnzbd","credential":"{client key}"}`},
	"PUT /downloaders/clients/{id}":                                         {Body: `{"kind":"sabnzbd","name":"Another name","address":"{download clients}/sabnzbd","category":"bloom-tv","revision":1}`},
	"DELETE /downloaders/clients/{id}":                                      {Path: "/downloaders/clients/{spare download client}"},
	"POST /downloaders/clients/{id}/test":                                   {},
	"POST /downloaders/downloads":                                           {Body: `{"release_id":"{search}.1000","client_id":"{spare download client}"}`},
	"POST /downloaders/downloads/{id}/send-again":                           {Path: "/downloaders/downloads/{uncertain download}/send-again"},
	"POST /downloaders/downloads/{id}/block":                                {Path: "/downloaders/downloads/{ended download}/block"},
	"POST /downloaders/blocked":                                             {Body: `{"release_id":"{search}.1000"}`},
	"DELETE /downloaders/blocked/{id}":                                      {},
	"POST /downloaders/downloads/{id}/retry":                                {Path: "/downloaders/downloads/{download}/retry"},
	"POST /downloaders/downloads/{id}/handled":                              {Path: "/downloaders/downloads/{ended download}/handled"},
	"GET /downloaders/downloads/{id}/removal":                               {Path: "/downloaders/downloads/{removable download}/removal"},
	"POST /downloaders/downloads/{id}/removal":                              {Path: "/downloaders/downloads/{removable download}/removal", Body: `{"way":"keep_files"}`},
	"POST /downloaders/downloads/{id}/give-up":                              {},
	"POST /indexers/definitions/before":                                     {Body: `{"id":"{tracker set}"}`},
	"POST /indexers/definitions/retry":                                      {},
	"POST /indexers/sites/{id}/definition/retry":                            {Path: "/indexers/sites/{defined site}/definition/retry"},
	"PUT /indexers/definitions/source":                                      {Body: `{"address":"https://sets.invalid/set.zip","allowed_hosts":["files.invalid"]}`},
	"PUT /indexers/definitions/set":                                         {Body: "{definitions}", Archive: true},
	"PUT /indexers/helper":                                                  {Body: `{"address":"{helper}/v1"}`},
	"DELETE /indexers/helper":                                               {},
	"POST /indexers/sites":                                                  {Body: `{"protocol":"newznab","name":"Another site","address":"{indexer}/newznab/api","api_key":"{indexer key}"}`},
	"PUT /indexers/sites/{id}":                                              {Body: `{"protocol":"newznab","name":"Another name","address":"{indexer}/newznab/api","searches_per_day":5,"revision":1}`},
	"DELETE /indexers/sites/{id}":                                           {Path: "/indexers/sites/{spare indexer site}"},
	"PUT /indexers/sites/{id}/enabled":                                      {Body: `{"enabled":false}`},
	"POST /indexers/sites/{id}/test":                                        {},
	"POST /backup/schedule/confirm-directory":                               {Body: `{"series":"0123456789abcdef0123456789abcdef","failed_at":"2026-03-04T05:06:07Z"}`},
	"POST /indexers/searches":                                               {Body: `{"kind":"text","text":"ubuntu"}`},
	"POST /indexers/releases/{id}/file":                                     {},
	"PUT /modules/{name}":                                                   {Body: `{"enabled":false}`},
	"POST /notification-channels":                                           {Body: channel, Stronger: &Call{Body: strongChannel}},
	"PUT /notification-channels/{id}":                                       {Body: channel, Stronger: &Call{Body: strongChannel}},
	"DELETE /notification-channels/{id}":                                    {},
	"POST /notification-channels/{id}/test":                                 {},
	"POST /password-reset/{code}":                                           {Body: `{"password":"` + password + `"}`},
	"PATCH /people/servers/{media_server_id}/users/{media_user_id}":         {Body: `{"disabled":true}`},
	"DELETE /people/servers/{media_server_id}/users/{media_user_id}":        {},
	"PUT /people/servers/{media_server_id}/users/{media_user_id}/expiry":    {Body: `{"expires_at":"{next year}"}`},
	"DELETE /people/servers/{media_server_id}/users/{media_user_id}/expiry": {},
	"POST /people/servers/{media_server_id}/users/{media_user_id}/password-reset": {},
	"POST /playback/watches/delete":                                               {Body: `{"watch_ids":["{watch}"]}`},
	"POST /playback/watches/{id}/message":                                         {Body: `{"text":"Hello"}`},
	"POST /playback/watches/{id}/stop":                                            {},
	"POST /problem-reports":                                                       {Body: `{"kind":"movie","provider_id":"{unreported title}","problem":"video","text":"Green picture"}`},
	"POST /problem-reports/{id}/comments":                                         {Body: `{"text":"Me too"}`},
	"POST /problem-reports/{id}/reopen":                                           {},
	"POST /problem-reports/{id}/resolve":                                          {},
	"POST /request-profiles":                                                      {Body: profile},
	"PUT /request-profiles/{id}":                                                  {Body: profile},
	"DELETE /request-profiles/{id}":                                               {Path: "/request-profiles/{spare profile}"},
	"POST /requests":                                                              {Body: `{"kind":"movie","provider_id":"5999","profile_id":"{profile}","seasons":[]}`},
	"DELETE /requests/{id}":                                                       {Path: "/requests/{closed request}"},
	"POST /requests/{id}/approve":                                                 {Body: reason},
	"POST /requests/{id}/cancel":                                                  {},
	"POST /requests/{id}/close":                                                   {Body: reason},
	"POST /requests/{id}/decline":                                                 {Body: reason},
	"POST /roles":                                                                 {Body: role, Stronger: &Call{Body: strongRole}},
	"PUT /roles/{id}":                                                             {Body: role, Stronger: &Call{Body: strongRole}},
	"DELETE /roles/{id}":                                                          {Stronger: &Call{Path: "/roles/{strong role}"}},
	"PUT /roles/{id}/request-quota":                                               {Body: quota},
	"DELETE /roles/{id}/request-quota":                                            {},
	"GET /stats/titles":                                                           {Query: "kind=movie"},
	"POST /titles/{provider}/{provider_id}/subscription":                          {},
	"DELETE /titles/{provider}/{provider_id}/subscription":                        {},
}

func preferences() string {
	events := []string{"created", "approved", "declined", "dispatched", "available", "failed", "playback.session_started"}
	for index, name := range events {
		events[index] = fmt.Sprintf(event, name)
	}
	return "[" + strings.Join(events, ",") + "]"
}

// parameterRecords names the record of each parameter, by the path before it. The first
// match counts.
var parameterRecords = [][2]string{
	{"/accounts/{role_id}", "{custom role}"},
	{"/accounts/{key_id}", "{key}"},
	{"/me/api-keys/{id}", "{key}"},
	{"/accounts/{id}", "{account}"},
	{"/auth/media-servers/{id}", "{server}"},
	{"/download-managers/{id}", "{manager}"},
	{"/imports/{id}", "{import}"},
	{"/invite/{code}", "{code}"},
	{"/invites/provisioning-failures/{id}", "{failure}"},
	{"/invites/{id}", "{invite}"},
	{"/me/sessions/{id}", "{session}"},
	{"/media-servers/{id}", "{server}"},
	{"/metadata/movies/{id}", "{asked title}"},
	{"/metadata/{id}", "28"},
	{"/downloaders/clients/{id}", "{download client}"},
	{"/downloaders/downloads/{id}", "{download}"},
	{"/downloaders/blocked/{id}", "{blocked release}"},
	{"/indexers/definitions/sites/{id}", "api"},
	{"/indexers/sites/{id}/form", "{defined site}"},
	{"/indexers/sites/{id}", "{indexer site}"},
	{"/modules/{name}", "downloaders"},
	{"/indexers/releases/{id}", "{search}.0"},
	{"/indexers/searches/{id}", "{search}"},
	{"/notification-channels/{id}", "{channel}"},
	{"/password-reset/{code}", "{reset}"},
	{"/problem-reports/{id}/reopen", "{resolved report}"},
	{"/problem-reports/{id}", "{report}"},
	{"/playback/watches/{id}", "{open watch}"},
	{"/request-profiles/{id}", "{profile}"},
	{"/requests/{id}/close", "{sent request}"},
	{"/requests/{id}/progress", "{sent request}"},
	{"/requests/{id}", "{request}"},
	{"/roles/{id}", "{custom role}"},
	{"/titles/{kind}", "movie"},
	{"/titles/{provider_id}/trail", "{asked title}"},
	{"/{media_server_id}", "{server}"},
	{"/people/{media_user_id}", "{media user}"},
	{"/{media_user_id}", "{viewer}"},
	{"/{library_id}", "{library}"},
	{"/{item_id}/children", "{series}"},
	{"/{item_id}", "{item}"},
	{"/{provider}", "tmdb"},
	{"/{provider_id}", "{followed title}"},
}

var parameter = regexp.MustCompile(`\{\w+\}`)

// Path fills the parameters of a route with the names of records.
func Path(route string) (string, error) {
	_, pattern, _ := strings.Cut(route, " ")
	var unknown []string
	path := parameter.ReplaceAllStringFunc(pattern, func(name string) string {
		before, after, _ := strings.Cut(pattern, name)
		for _, record := range parameterRecords {
			start, rest, _ := strings.Cut(record[0], name)
			if strings.Contains(record[0], name) && strings.HasPrefix(before, strings.TrimSuffix(start, "/")) && strings.HasPrefix(after, rest) {
				return record[1]
			}
		}
		unknown = append(unknown, name)
		return name
	})
	if len(unknown) > 0 {
		return "", fmt.Errorf("%s: give the parameters %q a record in test/runtime/access/calls.go", route, unknown)
	}
	return path, nil
}

// Check compares Calls and the matrix with the routes that a version mounts, so
// that no route stays without a call and without an expected result.
func Check(routes []string, matrix Matrix) error {
	var missing, unused []string
	for _, route := range routes {
		_, called := Calls[route]
		_, expected := matrix[route]
		_, pathErr := Path(route)
		if (!called && !strings.HasPrefix(route, "GET ")) || !expected || pathErr != nil {
			missing = append(missing, route)
		}
	}
	for route := range Calls {
		if !slices.Contains(routes, route) {
			unused = append(unused, route)
		}
	}
	for route := range matrix {
		if !slices.Contains(routes, route) && !slices.Contains(unused, route) {
			unused = append(unused, route)
		}
	}
	if len(routes) == 0 || len(missing) > 0 || len(unused) > 0 {
		slices.Sort(unused)
		return fmt.Errorf("test/runtime/access: of %d routes, these have no entry in Calls or matrix.txt: %q; these entries have no route: %q",
			len(routes), missing, unused)
	}
	return nil
}
