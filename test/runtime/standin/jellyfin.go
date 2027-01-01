package standin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

// Object is one JSON object of an outside API, with the field names of that API.
type Object = map[string]any

// JellyfinKey is the API key that the stand-in accepts.
const JellyfinKey = "stand-in-jellyfin-key"

// JellyfinPassword is the password of every person of the stand-in.
const JellyfinPassword = "plum-orbit-lantern-45-quiet" //nolint:gosec // Made up.

// Jellyfin is a media server with libraries, people, sessions and the history plugin.
type Jellyfin struct {
	*Server

	mu        sync.Mutex
	libraries []Object
	items     []Object
	users     []Object
	sessions  map[string]Object
	history   [][]any
	refused   map[string]bool
	held      map[string]chan struct{}
	pictures  chan struct{} // Images wait until it closes.
	signups   map[string]Signup
	listDelay time.Duration
	nextID    int
	nextRow   int
}

// NewJellyfin starts an empty media server on a private address.
func NewJellyfin(ctx context.Context, host string) (*Jellyfin, error) {
	j := &Jellyfin{sessions: map[string]Object{}, refused: map[string]bool{}, held: map[string]chan struct{}{}, signups: map[string]Signup{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /System/Info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{"ServerName": "Stand-in", "Version": "10.10.7", "Id": "stand-in"})
	})
	mux.HandleFunc("GET /Library/VirtualFolders", j.locked(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, j.libraries)
	}))
	mux.HandleFunc("GET /Items", j.locked(j.listItems))
	mux.HandleFunc("GET /Items/{id}/Images/{type}", j.holdingImages(j.locked(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if _, err := w.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil {
			return // Bloom is gone, so nobody waits for the image.
		}
	})))
	mux.HandleFunc("GET /Sessions", j.locked(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, slices.Collect(maps.Values(j.sessions)))
	}))
	mux.HandleFunc("GET /Users", func(w http.ResponseWriter, r *http.Request) {
		j.mu.Lock()
		delay := j.listDelay
		j.mu.Unlock()
		time.Sleep(delay)
		j.locked(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, j.users) })(w, r)
	})
	mux.HandleFunc("GET /Users/{id}", j.locked(j.getUser))
	mux.HandleFunc("POST /Users/New", j.signUp)
	mux.HandleFunc("POST /Users/{id}/Policy", j.holding(j.slowPolicy(j.locked(j.setPolicy))))
	mux.HandleFunc("DELETE /Users/{id}", j.locked(j.deleteUser))
	mux.HandleFunc("POST /Users/AuthenticateByName", j.authenticate)
	for _, path := range []string{"/Users/Password", "/Sessions/Logout", "/Sessions/{id}/Playing/Stop", "/Sessions/{id}/Message"} {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	}
	mux.HandleFunc("POST /user_usage_stats/submit_custom_query", j.locked(j.queryHistory))
	server, err := serve(ctx, host, mux)
	j.Server = server
	return j, err
}

func (j *Jellyfin) locked(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), `Token="`+JellyfinKey+`"`) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		next(w, r)
	}
}

// HoldChange makes the next change of a person's policy wait until Bloom gives up.
// The channel closes when Bloom asked for it.
func (j *Jellyfin) HoldChange(userID string) <-chan struct{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	asked := make(chan struct{})
	j.held[userID] = asked
	return asked
}

func (j *Jellyfin) holding(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		j.mu.Lock()
		asked := j.held[r.PathValue("id")]
		delete(j.held, r.PathValue("id"))
		j.mu.Unlock()
		if asked != nil {
			close(asked)
			<-r.Context().Done()
			return
		}
		next(w, r)
	}
}

// HoldImages makes each image wait until release is called or Bloom gives up.
func (j *Jellyfin) HoldImages() (release func()) {
	pictures := make(chan struct{})
	j.mu.Lock()
	defer j.mu.Unlock()
	j.pictures = pictures
	return func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.pictures = nil
		close(pictures)
	}
}

func (j *Jellyfin) holdingImages(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		j.mu.Lock()
		pictures := j.pictures
		j.mu.Unlock()
		if pictures != nil {
			select {
			case <-pictures:
			case <-r.Context().Done():
				return
			}
		}
		next(w, r)
	}
}

func (j *Jellyfin) newID() string {
	j.nextID++
	return fmt.Sprintf("%08x-0000-4000-8000-%012x", j.nextID, j.nextID)
}

// AddLibrary adds a library and returns its identifier.
func (j *Jellyfin) AddLibrary(name, kind string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	id := strings.ReplaceAll(j.newID(), "-", "")
	j.libraries = append(j.libraries, Object{"ItemId": id, "Name": name, "CollectionType": kind})
	return id
}

// AddItem adds a title to a library, with more fields if it needs them, and
// returns its identifier.
func (j *Jellyfin) AddItem(libraryID, kind, name string, fields ...Object) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	id := j.newID()
	item := Object{"Id": id, "ParentId": libraryID, "Type": kind, "Name": name, "RunTimeTicks": int64(time.Hour / 100)}
	for _, more := range fields {
		maps.Copy(item, more)
	}
	j.items = append(j.items, item)
	return id
}

// AddMovie adds a movie that the media server matched with TMDB.
func (j *Jellyfin) AddMovie(libraryID, name string, tmdbID int) {
	j.AddItem(libraryID, "Movie", name, Object{"ProviderIds": Object{"Tmdb": text(tmdbID)}})
}

// AddUser adds a person and returns the identifier.
func (j *Jellyfin) AddUser(name string, administrator bool) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.addUser(name, administrator)
}

func (j *Jellyfin) addUser(name string, administrator bool) string {
	id := j.newID()
	j.users = append(j.users, Object{"Id": id, "Name": name, "Policy": Object{
		"IsAdministrator": administrator, "IsDisabled": false, "EnableAllFolders": true,
	}})
	return id
}

// Promote makes a person an administrator of the media server.
func (j *Jellyfin) Promote(id string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.policy(id)["IsAdministrator"] = true
}

// UserID returns the identifier of the person with this name, or nothing.
func (j *Jellyfin) UserID(name string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, user := range j.users {
		if user["Name"] == name {
			return text(user["Id"])
		}
	}
	return ""
}

// FirstItem returns a library and an item in it.
func (j *Jellyfin) FirstItem() (library, item string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.items) == 0 {
		return "", ""
	}
	return text(j.items[0]["ParentId"]), text(j.items[0]["Id"])
}

// HasUser reports whether a person with this name exists.
func (j *Jellyfin) HasUser(name string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.ContainsFunc(j.users, func(user Object) bool { return user["Name"] == name })
}

// Disabled reports whether the media server refuses this person.
func (j *Jellyfin) Disabled(id string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.policy(id)["IsDisabled"] == true
}

// Enabled tells for each person whether they can sign in.
func (j *Jellyfin) Enabled() map[string]bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	enabled := make(map[string]bool, len(j.users))
	for _, user := range j.users {
		id := text(user["Id"])
		enabled[id] = j.policy(id)["IsDisabled"] != true
	}
	return enabled
}

// Enable lets a person in again, as an administrator of the media server can.
func (j *Jellyfin) Enable(id string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.policy(id)["IsDisabled"] = false
}

// RefuseChanges makes each change to the person with this name fail, or work again.
// The person can still be created, so a signup stops halfway.
func (j *Jellyfin) RefuseChanges(name string, refuse bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.refused[name] = refuse
}

// Connect reports an open app of a person that plays nothing.
func (j *Jellyfin) Connect(userID, device string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sessions[device] = Object{
		"Id": device, "UserId": userID, "UserName": j.find(j.users, userID)["Name"], "DeviceId": device,
		"DeviceName": device, "Client": "Stand-in app", "LastActivityDate": time.Now().UTC(),
		"SupportsMediaControl": true, "SupportedCommands": []string{"DisplayMessage"},
		"PlayState": Object{"PositionTicks": int64(time.Minute / 100), "IsPaused": false, "PlayMethod": "DirectPlay"},
	}
}

// Play reports that a person watches an item, until Stop. More fields change what the
// app says about itself.
func (j *Jellyfin) Play(userID, device, itemID string, fields ...Object) {
	j.Connect(userID, device)
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, more := range fields {
		maps.Copy(j.sessions[device], more)
	}
	j.sessions[device]["NowPlayingItem"] = j.find(j.items, itemID)
}

// Stop ends the session of a device.
func (j *Jellyfin) Stop(device string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.sessions, device)
}

// AddHistory adds one row to the history plugin. A negative duration makes a row
// that Bloom must skip.
func (j *Jellyfin) AddHistory(userID, itemID, name string, started time.Time, seconds int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.nextRow++ // A row number is never used again, also after ClearHistory.
	j.history = append(j.history, []any{
		j.nextRow, started.UTC().Format(time.DateTime), userID, itemID, "Movie", name,
		"DirectPlay", "Stand-in app", "Old device", seconds,
	})
}

// ClearHistory empties the history plugin.
func (j *Jellyfin) ClearHistory() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.history = nil
}

func (j *Jellyfin) listItems(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	parent, ids, kinds := query.Get("parentId"), query.Get("ids"), query.Get("includeItemTypes")
	found := []Object{}
	for _, item := range j.items {
		if (parent == "" || item["ParentId"] == parent) && (kinds == "" || item["Type"] == kinds) &&
			(ids == "" || slices.Contains(strings.Split(ids, ","), text(item["Id"]))) {
			found = append(found, item)
		}
	}
	writeJSON(w, Object{"Items": found, "TotalRecordCount": len(found)})
}

func (j *Jellyfin) getUser(w http.ResponseWriter, r *http.Request) {
	user := j.find(j.users, r.PathValue("id"))
	if user == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, user)
}

// Signup says how the media server treats the signup of one person.
type Signup struct {
	Before, After time.Duration // How long it works before and after the person exists.
	Policy        time.Duration // How long it needs for each change of the person.
	Abandon       bool          // It stops when Bloom is gone before the person exists.
	Refuse        bool          // It refuses the name.
}

// TreatSignup sets what happens when a person with this name signs up.
func (j *Jellyfin) TreatSignup(name string, signup Signup) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.signups[name] = signup
}

// SlowUserList makes each list of the people take this long.
func (j *Jellyfin) SlowUserList(delay time.Duration) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.listDelay = delay
}

func (j *Jellyfin) treatment(name string) Signup {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.signups[name]
}

// signUp creates a person. Like a real server, it goes on when Bloom is gone.
func (j *Jellyfin) signUp(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	var person struct{ Name string }
	if err != nil || json.Unmarshal(body, &person) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	signup := j.treatment(person.Name)
	if signup.Refuse {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	select {
	case <-time.After(signup.Before):
	case <-abandoned(r, signup):
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	answer := httptest.NewRecorder()
	j.locked(j.createUser)(answer, r)
	time.Sleep(signup.After)
	w.WriteHeader(answer.Code)
	if _, err := w.Write(answer.Body.Bytes()); err != nil {
		return // Bloom is gone, so nobody waits for the answer.
	}
}

func abandoned(r *http.Request, signup Signup) <-chan struct{} {
	if signup.Abandon {
		return r.Context().Done()
	}
	return nil
}

func (j *Jellyfin) slowPolicy(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		j.mu.Lock()
		name := text(j.find(j.users, r.PathValue("id"))["Name"])
		j.mu.Unlock()
		select {
		case <-time.After(j.treatment(name).Policy):
			next(w, r)
		case <-r.Context().Done():
		}
	}
}

func (j *Jellyfin) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name, Password string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name == "" || body.Password == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	writeJSON(w, j.find(j.users, j.addUser(body.Name, false)))
}

// authenticate checks the password of a person. It needs no key, as the real one.
func (j *Jellyfin) authenticate(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Pw string }
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body.Pw == JellyfinPassword {
		for _, user := range j.users {
			if user["Name"] == body.Username {
				writeJSON(w, Object{"User": user, "AccessToken": "stand-in-token"})
				return
			}
		}
	}
	w.WriteHeader(http.StatusUnauthorized)
}

// Save returns a function that brings the people and their rights back.
func (j *Jellyfin) Save() func() {
	j.mu.Lock()
	defer j.mu.Unlock()
	saved := copyAll(j.users)
	return func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.users = copyAll(saved)
	}
}

// copyAll copies each object, but not the objects in it. The stand-ins replace those.
func copyAll(values []Object) []Object {
	copies := make([]Object, 0, len(values))
	for _, value := range values {
		copies = append(copies, maps.Clone(value))
	}
	return copies
}

func (j *Jellyfin) setPolicy(w http.ResponseWriter, r *http.Request) {
	user := j.changeable(w, r)
	if user == nil {
		return
	}
	var policy Object
	if err := json.NewDecoder(r.Body).Decode(&policy); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	user["Policy"] = policy
	w.WriteHeader(http.StatusNoContent)
}

func (j *Jellyfin) deleteUser(w http.ResponseWriter, r *http.Request) {
	user := j.changeable(w, r)
	if user == nil {
		return
	}
	j.users = slices.DeleteFunc(j.users, func(other Object) bool { return other["Id"] == user["Id"] })
	w.WriteHeader(http.StatusNoContent)
}

// changeable answers the request itself when the change is not possible.
func (j *Jellyfin) changeable(w http.ResponseWriter, r *http.Request) Object {
	user := j.find(j.users, r.PathValue("id"))
	if user == nil {
		http.NotFound(w, r)
		return nil
	}
	if j.refused[text(user["Name"])] {
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	return user
}

// queryHistory answers the one query that Bloom sends: the rows after a row number.
func (j *Jellyfin) queryHistory(w http.ResponseWriter, r *http.Request) {
	var body struct{ CustomQueryString string }
	var after int
	err := json.NewDecoder(r.Body).Decode(&body)
	_, condition, found := strings.Cut(body.CustomQueryString, "WHERE rowid > ")
	if _, scanErr := fmt.Sscan(condition, &after); err != nil || !found || scanErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	writeJSON(w, Object{
		"colums": []string{
			"rowid", "DateCreated", "UserId", "ItemId", "ItemType", "ItemName",
			"PlaybackMethod", "ClientName", "DeviceName", "PlayDuration",
		},
		"results": slices.DeleteFunc(slices.Clone(j.history), func(row []any) bool {
			number, ok := row[0].(int)
			return !ok || number <= after
		}), "message": "",
	})
}

func (j *Jellyfin) policy(id string) Object {
	policy, ok := j.find(j.users, id)["Policy"].(Object)
	if !ok {
		return Object{}
	}
	return policy
}

func (*Jellyfin) find(values []Object, id string) Object {
	for _, value := range values {
		if value["Id"] == id {
			return value
		}
	}
	return nil
}

func text(value any) string { return fmt.Sprint(value) }
