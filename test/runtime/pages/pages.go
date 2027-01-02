// Package pages lists what the outage check reads: every GET route of the API,
// and every address of the web app.
package pages

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Read is how the outage check reads one route: by a path, or not, for a reason.
// Names in braces are filled by the check.
type Read struct{ Path, Reason string }

const title = "/metadata/movies/3000"

// Routes has an entry for each GET route of the route table, without "/api/v1".
var Routes = map[string]Read{
	"/accounts":                       {Path: "/accounts"},
	"/accounts/{id}":                  {Path: "/accounts/{account}"},
	"/accounts/{id}/api-keys":         {Path: "/accounts/{account}/api-keys"},
	"/me/api-keys":                    {Path: "/me/api-keys"},
	"/accounts/{id}/discord":          {Path: "/accounts/{account}/discord"},
	"/accounts/{id}/media-users":      {Path: "/accounts/{account}/media-users"},
	"/accounts/{id}/request-quota":    {Path: "/accounts/{account}/request-quota"},
	"/activity":                       {Path: "/activity"},
	"/alerts":                         {Path: "/alerts"},
	"/backup":                         {Path: "/backup"},
	"/backup/schedule":                {Path: "/backup/schedule"},
	"/auth/me":                        {Path: "/auth/me"},
	"/auth/oidc/callback":             {Reason: "only an identity provider sends people here"},
	"/auth/permissions":               {Path: "/auth/permissions"},
	"/auth/providers":                 {Path: "/auth/providers"},
	"/calendar":                       {Path: "/calendar?from=2027-01-01&to=2027-01-31"},
	"/connections":                    {Path: "/connections"},
	"/download-managers":              {Path: "/download-managers"},
	"/download-managers/{id}/options": {Path: "/download-managers/{other}/options"},
	"/exports/activity":               {Path: "/exports/activity"},
	"/exports/watches":                {Path: "/exports/watches"},
	"/imports":                        {Path: "/imports"},
	"/imports/{id}":                   {Path: "/imports/{import}"},
	"/invite/{code}":                  {Path: "/invite/{code}"},
	"/invites":                        {Path: "/invites"},
	"/invites/provisioning-failures":  {Path: "/invites/provisioning-failures"},
	"/invites/servers":                {Path: "/invites/servers"},
	"/invites/servers/{media_server_id}/libraries": {Path: "/invites/servers/{server}/libraries"},
	"/invites/{id}":                                      {Path: "/invites/{invite}"},
	"/downloaders/clients":                               {Reason: "the module is off, so it answers 404"},
	"/downloaders/targets":                               {Reason: "the module is off, so it answers 404"},
	"/downloaders/blocked":                               {Reason: "the module is off, so it answers 404"},
	"/downloaders/downloads":                             {Reason: "the module is off, so it answers 404"},
	"/downloaders/downloads/{id}":                        {Reason: "the module is off, so it answers 404"},
	"/downloaders/downloads/{id}/removal":                {Reason: "the module is off, so it answers 404"},
	"/indexers/definitions":                              {Reason: "the module is off, so it answers 404"},
	"/indexers/helper":                                   {Reason: "the module is off, so it answers 404"},
	"/indexers/definitions/sites":                        {Reason: "the module is off, so it answers 404"},
	"/indexers/definitions/sites/{id}":                   {Reason: "the module is off, so it answers 404"},
	"/indexers/searches/{id}":                            {Reason: "the module is off, so it answers 404"},
	"/indexers/searches/{id}/results":                    {Reason: "the module is off, so it answers 404"},
	"/indexers/sites/{id}/form":                          {Reason: "the module is off, so it answers 404"},
	"/indexers/sites":                                    {Reason: "the module is off, so it answers 404"},
	"/modules":                                           {Path: "/modules"},
	"/library/recently-added":                            {Path: "/library/recently-added"},
	"/me/account":                                        {Path: "/me/account"},
	"/me/contact":                                        {Path: "/me/contact"},
	"/me/followed-titles":                                {Path: "/me/followed-titles"},
	"/me/media-users":                                    {Path: "/me/media-users"},
	"/me/notification-preferences":                       {Path: "/me/notification-preferences"},
	"/me/sessions":                                       {Path: "/me/sessions"},
	"/me/signup-help":                                    {Path: "/me/signup-help"},
	"/media-servers":                                     {Path: "/media-servers"},
	"/media-servers/{id}":                                {Path: "/media-servers/{server}"},
	"/media-servers/{id}/exclusions":                     {Path: "/media-servers/{server}/exclusions"},
	"/media-servers/{id}/items/{item_id}":                {Path: "/media-servers/{server}/items/{item}"},
	"/media-servers/{id}/items/{item_id}/children":       {Path: "/media-servers/{server}/items/{series}/children"},
	"/media-servers/{id}/items/{item_id}/history":        {Path: "/media-servers/{server}/items/{item}/history"},
	"/media-servers/{id}/items/{item_id}/image":          {Path: "/media-servers/{server}/items/{item}/image?type=Primary"},
	"/media-servers/{id}/libraries":                      {Path: "/media-servers/{server}/libraries"},
	"/media-servers/{id}/libraries/catalog":              {Path: "/media-servers/{server}/libraries/catalog"},
	"/media-servers/{id}/libraries/{library_id}/genres":  {Path: "/media-servers/{server}/libraries/{library}/genres"},
	"/media-servers/{id}/libraries/{library_id}/growth":  {Path: "/media-servers/{server}/libraries/{library}/growth"},
	"/media-servers/{id}/libraries/{library_id}/items":   {Path: "/media-servers/{server}/libraries/{library}/items"},
	"/media-servers/{id}/libraries/{library_id}/recent":  {Path: "/media-servers/{server}/libraries/{library}/recent"},
	"/media-servers/{id}/libraries/{library_id}/stale":   {Path: "/media-servers/{server}/libraries/{library}/stale"},
	"/media-servers/{id}/sign-in":                        {Path: "/media-servers/{server}/sign-in"},
	"/media-servers/{id}/signup-help":                    {Path: "/media-servers/{server}/signup-help"},
	"/media-servers/{id}/users":                          {Path: "/media-servers/{server}/users"},
	"/media-servers/{id}/users/{media_user_id}/timeline": {Path: "/media-servers/{server}/users/{viewer}/timeline"},
	"/metadata/collections/{id}":                         {Path: "/metadata/collections/10"},
	"/metadata/discover/movies":                          {Path: "/metadata/discover/movies"},
	"/metadata/discover/movies/genres/{id}":              {Path: "/metadata/discover/movies/genres/28"},
	"/metadata/discover/movies/popular":                  {Path: "/metadata/discover/movies/popular"},
	"/metadata/discover/movies/studios/{id}":             {Path: "/metadata/discover/movies/studios/2"},
	"/metadata/discover/movies/upcoming":                 {Path: "/metadata/discover/movies/upcoming"},
	"/metadata/discover/series":                          {Path: "/metadata/discover/series"},
	"/metadata/discover/series/genres/{id}":              {Path: "/metadata/discover/series/genres/18"},
	"/metadata/discover/series/networks/{id}":            {Path: "/metadata/discover/series/networks/213"},
	"/metadata/discover/series/popular":                  {Path: "/metadata/discover/series/popular"},
	"/metadata/discover/series/upcoming":                 {Path: "/metadata/discover/series/upcoming"},
	"/metadata/discover/trending":                        {Path: "/metadata/discover/trending"},
	"/metadata/genres":                                   {Path: "/metadata/genres?kind=movie"},
	"/metadata/keywords/{id}":                            {Path: "/metadata/keywords/5"},
	"/metadata/movies/{id}":                              {Path: title},
	"/metadata/movies/{id}/ratings":                      {Path: title + "/ratings"},
	"/metadata/networks/{id}":                            {Path: "/metadata/networks/213"},
	"/metadata/people/{id}":                              {Path: "/metadata/people/31"},
	"/metadata/providers/omdb/key":                       {Path: "/metadata/providers/omdb/key"},
	"/metadata/providers/tmdb/key":                       {Path: "/metadata/providers/tmdb/key"},
	"/metadata/search":                                   {Path: "/metadata/search?q=title"},
	"/metadata/series/{id}":                              {Path: "/metadata/series/2001"},
	"/metadata/series/{id}/ratings":                      {Path: "/metadata/series/2001/ratings"},
	"/metadata/studios/{id}":                             {Path: "/metadata/studios/2"},
	"/metadata/watch-providers":                          {Path: "/metadata/watch-providers?kind=movie"},
	"/metadata/watch-regions":                            {Path: "/metadata/watch-regions"},
	"/notification-channels":                             {Path: "/notification-channels"},
	"/notification-channels/{id}":                        {Path: "/notification-channels/{channel}"},
	"/notification-channels/{id}/deliveries":             {Path: "/notification-channels/{channel}/deliveries"},
	"/password-reset/{code}":                             {Path: "/password-reset/{reset}"},
	"/people/servers":                                    {Path: "/people/servers"},
	"/people/servers/{media_server_id}/libraries":        {Path: "/people/servers/{server}/libraries"},
	"/people/servers/{media_server_id}/users":            {Path: "/people/servers/{server}/users"},
	"/playback/history":                                  {Path: "/playback/history"},
	"/playback/now":                                      {Path: "/playback/now"},
	"/playback/watches/{id}":                             {Path: "/playback/watches/{watch}"},
	"/playback/watches/{id}/positions":                   {Path: "/playback/watches/{watch}/positions"},
	"/problem-reports":                                   {Path: "/problem-reports"},
	"/problem-reports/{id}":                              {Path: "/problem-reports/{report}"},
	"/request-profiles":                                  {Path: "/request-profiles"},
	"/requests":                                          {Path: "/requests"},
	"/requests/quota":                                    {Path: "/requests/quota"},
	"/requests/requesters":                               {Path: "/requests/requesters"},
	"/requests/{id}":                                     {Path: "/requests/{stopped request}"},
	"/requests/{id}/progress":                            {Path: "/requests/{other request}/progress"},
	"/roles":                                             {Path: "/roles"},
	"/roles/{id}/request-quota":                          {Path: "/roles/{role}/request-quota"},
	"/stats/concurrency":                                 {Path: "/stats/concurrency"},
	"/stats/daily":                                       {Path: "/stats/daily"},
	"/stats/libraries":                                   {Path: "/stats/libraries"},
	"/stats/me":                                          {Path: "/stats/me"},
	"/stats/overview":                                    {Path: "/stats/overview"},
	"/stats/patterns":                                    {Path: "/stats/patterns"},
	"/stats/titles":                                      {Path: "/stats/titles?kind=movie"},
	"/stats/users":                                       {Path: "/stats/users"},
	"/stats/users/{media_server_id}/{media_user_id}":     {Path: "/stats/users/{server}/{viewer}"},
	"/titles/{kind}/{provider}/{provider_id}/trail":      {Path: "/titles/movie/tmdb/3000/trail"},
	"/version": {Path: "/version"},
}

// CheckRoutes compares Routes with the route table of Bloom, so that a new route
// cannot stay unread without a reason.
func CheckRoutes(table []byte) error {
	known, missing := maps.Clone(Routes), []string{}
	for _, route := range getRoutes(table) {
		if read, ok := known[route]; !ok || (read.Path == "") == (read.Reason == "") {
			missing = append(missing, route)
		}
		delete(known, route)
	}
	if len(known) == len(Routes) {
		return fmt.Errorf("the route table has none of the %d known routes, so nothing was compared", len(known))
	}
	if len(missing) > 0 || len(known) > 0 {
		return fmt.Errorf("test/runtime/pages: give these GET routes a path or a reason: %q; these do not exist: %q",
			missing, slices.Sorted(maps.Keys(known)))
	}
	return nil
}

// getRoutes returns the GET routes of the route table, without "/api/v1".
func getRoutes(table []byte) []string {
	var routes []string
	for line := range strings.Lines(string(table)) {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "GET" {
			routes = append(routes, strings.TrimPrefix(fields[1], "/api/v1"))
		}
	}
	return routes
}

var (
	routerPath = regexp.MustCompile(`^( *)path: "([^"]+)",$`)
	parameter  = regexp.MustCompile(`:\w+|\*`)
)

// Web returns each address of the web app from the source of its router. A
// parameter gets a made-up value, because the server answers each address with
// the same page. Children are indented below their parent.
func Web(router []byte) ([]string, error) {
	type parent struct {
		indent int
		path   string
	}
	var parents []parent
	var addresses []string
	for line := range strings.Lines(string(router)) {
		match := routerPath.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if match == nil || match[2] == "*" {
			continue
		}
		indent := len(match[1])
		for len(parents) > 0 && parents[len(parents)-1].indent >= indent {
			parents = parents[:len(parents)-1]
		}
		path := match[2]
		if len(parents) > 0 {
			path = strings.TrimSuffix(parents[len(parents)-1].path, "/") + "/" + path
		}
		parents = append(parents, parent{indent, path})
		if short, ok := strings.CutSuffix(path, "?"); ok { // Its last part can be left out.
			addresses, path = append(addresses, parameter.ReplaceAllString(short[:strings.LastIndex(short, "/")], "1")), short
		}
		addresses = append(addresses, parameter.ReplaceAllString(path, "1"))
	}
	if len(addresses) < 2 {
		return nil, fmt.Errorf("found %d addresses in the router of the web app", len(addresses))
	}
	return addresses, nil
}

// patternLine finds the pages in the router. The ones below /admin are deeper.
var patternLine = regexp.MustCompile(`(?m)^( +)path: "([^"]+)"`)

// Patterns returns each page of the router with its parameters, without the start page.
func Patterns(router []byte) []string {
	var patterns []string
	for _, match := range patternLine.FindAllStringSubmatch(string(router), -1) {
		pattern := "/" + strings.TrimPrefix(match[2], "/")
		if len(match[1]) > 8 {
			pattern = "/admin" + pattern
		}
		if pattern != "/" && pattern != "/*" {
			patterns = append(patterns, pattern)
		}
	}
	return patterns
}

// CheckPages compares the pages that have a parameter with the values in the source of the
// upgrade check, so that a new one without a value is found here, and not first in a run.
func CheckPages(router, upgradeCheck []byte) error {
	var missing []string
	patterns := Patterns(router)
	for _, pattern := range patterns {
		if strings.ContainsAny(pattern, ":*") && !strings.Contains(string(upgradeCheck), `"`+pattern+`"`) {
			missing = append(missing, pattern)
		}
	}
	if len(patterns) == 0 || len(missing) > 0 {
		return fmt.Errorf("of %d pages, these have no value in olderPages in test/runtime/pages_test.go: %q", len(patterns), missing)
	}
	return nil
}
