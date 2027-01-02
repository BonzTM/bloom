package standin

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strings"
	"sync"
)

const (
	// PictureSiteID is the definition of /pictures. It does what NexusPHP does: its login form
	// has a picture, which belongs to a hidden field and is good for one answer.
	PictureSiteID = "picturesite"
	// PictureSitePath is where the site is.
	PictureSitePath = "/pictures"
)

const pictureSiteDefinition = `# Written for the tests of Bloom.
id: picturesite
name: Picture site
type: private
language: en-US
links: [https://pictures.invalid/]
settings:
  - {name: username, type: text, label: Username}
  - {name: password, type: password, label: Password}
caps:
  categorymappings: [{id: 1, cat: Movies}]
  modes: {search: [q]}
login:
  path: login.php
  method: form
  form: form[action="takelogin.php"]
  captcha: {type: image, selector: "img[alt=\"CAPTCHA\"]", input: imagestring}
  inputs: {username: "{{ .Config.username }}", password: "{{ .Config.password }}"}
  error: [{selector: "td.embedded:has(h2:contains(\"failed\"))"}]
  test: {path: index.php, selector: "a[href=\"logout.php\"]"}
search:
  paths: [{path: torrents.php}]
  inputs: {search: "{{ .Keywords }}"}
  rows: {selector: "tr:has(a)"}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: i}
`

// firstWidth is the width of a picture with the number 0. So whoever "reads" one sees its number.
const firstWidth = 100

// pictures is the state of the site.
type pictures struct {
	mu sync.Mutex
	// given is the number of the last picture, and open those that had no answer yet.
	given int
	open  map[string]bool
	// session is the number of the last one, and known says that the site knows it.
	session int
	known   bool
	// isLong says that the form has a long hidden field, as some frameworks write one.
	isLong bool
}

// longState is nearly the most that Bloom keeps of a form.
const longState = 31 << 10

// LongPictureForm gives the login form of /pictures a long hidden field, or takes it away.
func (i *Indexer) LongPictureForm(on bool) {
	i.pictures.mu.Lock()
	defer i.pictures.mu.Unlock()
	i.pictures.isLong = on
}

// EndPictureLogin makes /pictures forget its session.
func (i *Indexer) EndPictureLogin() {
	i.pictures.mu.Lock()
	defer i.pictures.mu.Unlock()
	i.pictures.known = false
}

// ReadPicture is what a person sees in a picture of the site.
func ReadPicture(data []byte) (string, error) {
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("the picture: %w", err)
	}
	return textOfPicture(size.Width - firstWidth), nil
}

func textOfPicture(number int) string { return fmt.Sprintf("aB%d+x", number) }

func (p *pictures) form(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	p.given++
	hash := fmt.Sprint("hash-", p.given)
	p.open[hash] = true
	state := ""
	if p.isLong {
		state = `<input type="hidden" name="state" value="` + strings.Repeat("s", longState) + `">`
	}
	p.mu.Unlock()
	writeText(w, "text/html", `<form method="post" action="takelogin.php"><table><tr><td><input type="text" name="username"><tr><td><input type="password" name="password">`+
		`<tr><td><img src="image.php?action=regimage&amp;imagehash=`+hash+`" border="0" alt="CAPTCHA" />`+
		`<tr><td><input type="text" name="imagestring"><input type="hidden" name="imagehash" value="`+hash+`">`+state+`</table></form>`)
}

// guestOf is the cookie that belongs to a picture.
func guestOf(number int) string { return fmt.Sprint(passwordSession, "guest-", number) }

// image begins the session of the visitor, as the script of many sites does. The page before it
// has no cookie.
func (p *pictures) image(w http.ResponseWriter, r *http.Request) {
	number := 0
	if _, err := fmt.Sscanf(r.URL.Query().Get("imagehash"), "hash-%d", &number); err != nil {
		http.NotFound(w, r)
		return
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, firstWidth+number, 30))); err != nil {
		panic(err) // It writes into memory.
	}
	http.SetCookie(w, &http.Cookie{Name: "guest", Value: guestOf(number), Path: "/"}) //nolint:gosec // The stand-in has no HTTPS.
	w.Header().Set("Content-Type", "image/png")
	if _, err := w.Write(data.Bytes()); err != nil {
		return // The caller is gone.
	}
}

func (p *pictures) signIn(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	hash, number := r.PostFormValue("imagehash"), 0
	_, err := fmt.Sscanf(hash, "hash-%d", &number)
	guest, cookieErr := r.Cookie("guest")
	isRead := err == nil && p.open[hash] && r.PostFormValue("imagestring") == textOfPicture(number)
	delete(p.open, hash)
	if !isRead || cookieErr != nil || guest.Value != guestOf(number) || p.isLong && len(r.PostFormValue("state")) != longState || r.PostFormValue("username") != "me" || r.PostFormValue("password") != SitePassword {
		writeText(w, "text/html", `<table><tr><td class="embedded"><h2>Login failed!</h2></table>`)
		return
	}
	p.session, p.known = p.session+1, true
	http.SetCookie(w, &http.Cookie{Name: "session", Value: fmt.Sprint(passwordSession, "picture-", p.session), Path: "/", HttpOnly: true}) //nolint:gosec // The same.
	http.Redirect(w, r, PictureSitePath+"/index.php", http.StatusFound)
}

func (p *pictures) page(text string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session")
		p.mu.Lock()
		known := err == nil && p.known && cookie.Value == fmt.Sprint(passwordSession, "picture-", p.session)
		p.mu.Unlock()
		if !known {
			http.Redirect(w, r, PictureSitePath+"/login.php", http.StatusFound)
			return
		}
		writeText(w, "text/html", `<a href="logout.php">Logout</a>`+text)
	}
}

func addPictureSite(mux *http.ServeMux, sites *Indexer) {
	p := &sites.pictures
	p.open = map[string]bool{}
	mux.HandleFunc("GET "+PictureSitePath+"/login.php", p.form)
	mux.HandleFunc("GET "+PictureSitePath+"/image.php", p.image)
	mux.HandleFunc("POST "+PictureSitePath+"/takelogin.php", p.signIn)
	mux.HandleFunc("GET "+PictureSitePath+"/index.php", p.page(""))
	mux.HandleFunc("GET "+PictureSitePath+"/torrents.php", p.page(`<table><tr><td><a href="get.php">Behind a picture</a><td><i>1 GB</i></table>`))
}
