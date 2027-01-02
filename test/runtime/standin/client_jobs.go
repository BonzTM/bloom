package standin

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// AddFault is what goes wrong while Bloom gives a client a job.
type AddFault string

// The faults of a real network. The first three leave a job, and the others do not.
const (
	AddCut            AddFault = "the connection is cut after the whole request"
	AddProxyAccepted  AddFault = "a proxy answers 502, and the client has the job"
	AddHiddenAccepted AddFault = "the connection is cut, and the job shows later"
	AddProxyRefused   AddFault = "a proxy answers 502, and the client got nothing"
	AddRefused        AddFault = "the client refuses the file, as the real program does"
	AddOtherText      AddFault = "an answer 200 with something else, such as a page to sign in"
	AddLoginEnded     AddFault = "the login ends during the upload"
)

// ClientJob is a job that a client accepted. Name has the mark at SABnzbd and NZBGet, and
// Tags has it at qBittorrent.
type ClientJob struct {
	Client, ID, Name, Tags, Category string
	File                             []byte
	// InBase64 says that File is as NZBGet gets it. Content decodes it, after the answer.
	InBase64                 bool
	Hidden, Finished, Paused bool
	// Stays is a job that a removal leaves, for a check that removes it many times.
	Stays bool
	// Failure makes it a failed job, in the words of the client.
	Failure string
	// Broken makes qBittorrent send a size that is no number.
	Broken bool
	// Got is how many more bytes it has than at its start.
	Got int
}

// Mark is the one of Bloom in this job.
func (j ClientJob) Mark() string { return string(core.FindDownloadMark(j.Name + " " + j.Tags)) }

// clientJobs is what the clients have. The maps are for each kind, such as "sabnzbd".
type clientJobs struct {
	jobs   []ClientJob
	number int
	faults map[string]AddFault
	away   map[string]bool
	merges bool
	// before runs at each question for the categories until it returns true, and taken once
	// when the client has the job and has not answered yet.
	before map[string]func() bool
	taken  map[string]func()
	// changes are the calls that remove or pause a job, such as "sabnzbd delete 101".
	// changeFaults make them fail, and listed runs at each question for the jobs until it
	// returns true.
	changes      []string
	changeFaults map[string]AddFault
	listed       map[string]func() bool
}

// Fault makes each following addition at this kind fail, until it is "".
func (d *DownloadClients) Fault(kind string, fault AddFault) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.faults[kind] = fault
}

// Away makes a client refuse every call, as a proxy in front of it does.
func (d *DownloadClients) Away(kind string, away bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.away[kind] = away
}

// Merges switches the merging of trackers of qBittorrent.
func (d *DownloadClients) Merges(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.merges = on
}

// BeforeAdd runs at each question for the categories, until it returns true. Bloom asks for
// them after it stored its intent and before it adds a job.
func (d *DownloadClients) BeforeAdd(kind string, run func() bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.before[kind] = run
}

// Taken runs once, when the client has a job and has not answered.
func (d *DownloadClients) Taken(kind string, run func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.taken[kind] = run
}

// Jobs are all that a kind accepted, with those of others.
func (d *DownloadClients) Jobs(kind string) []ClientJob {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(d.jobs), func(job ClientJob) bool { return job.Client != kind })
}

// Change edits each job, such as to show or finish it. A job with false goes away.
func (d *DownloadClients) Change(change func(*ClientJob) bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	kept := d.jobs[:0]
	for _, job := range d.jobs {
		if change(&job) {
			kept = append(kept, job)
		}
	}
	d.jobs = kept
}

// Put adds a job of somebody else.
func (d *DownloadClients) Put(job ClientJob) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.jobs = append(d.jobs, job)
}

// Content is the file that the client got.
func (j ClientJob) Content() ([]byte, error) {
	if !j.InBase64 {
		return j.File, nil
	}
	return base64.StdEncoding.DecodeString(string(j.File))
}

func take(hooks map[string]func(), kind string) func() {
	run := hooks[kind]
	delete(hooks, kind)
	if run == nil {
		return func() {}
	}
	return run
}

// add takes a job and answers as the fault says. refused is how this kind answers with an
// error, and ended how it refuses a login.
func (d *DownloadClients) add(w http.ResponseWriter, job ClientJob, accepted func(ClientJob), refused, ended func()) {
	d.mu.Lock()
	fault := d.faults[job.Client]
	stored := fault == "" || fault == AddCut || fault == AddProxyAccepted || fault == AddHiddenAccepted
	if stored {
		d.number++
		if job.ID == "" {
			job.ID = strconv.Itoa(100 + d.number)
		}
		job.Hidden = fault == AddHiddenAccepted
		d.jobs = append(d.jobs, job)
	}
	run := take(d.taken, job.Client)
	d.mu.Unlock()
	run()
	switch fault {
	case AddCut, AddHiddenAccepted:
		cut(w)
	case AddProxyAccepted, AddProxyRefused:
		http.Error(w, "<html><body>502 Bad Gateway</body></html>", http.StatusBadGateway)
	case AddRefused:
		refused()
	case AddOtherText:
		writeText(w, "text/html", "<!doctype html><html><body>Sign in</body></html>")
	case AddLoginEnded:
		ended()
	default:
		accepted(job)
	}
}

func readAll(file io.ReadCloser) []byte {
	content, err := io.ReadAll(file)
	if err != nil || file.Close() != nil {
		return nil
	}
	return content
}

func cut(w http.ResponseWriter) {
	connection, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = connection.Close()
}

func answer(w http.ResponseWriter, value any) {
	text, err := json.Marshal(value)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeText(w, "application/json", string(text))
}

// left is how many bytes of an unfinished job are missing.
func (j ClientJob) left() int { return 1<<20 - j.Got }

func word(job ClientJob, paused, runs string) string {
	if job.Paused {
		return paused
	}
	return runs
}

// visible are the jobs in a list of this kind.
func (d *DownloadClients) visible(kind string, finished bool) []ClientJob {
	return slices.DeleteFunc(d.Jobs(kind), func(job ClientJob) bool { return job.Hidden || (job.Finished || job.Failure != "") != finished })
}

func (d *DownloadClients) addSABnzbd(w http.ResponseWriter, r *http.Request, content []byte) {
	if _, _, err := r.FormFile("name"); err != nil {
		writeText(w, "application/json", `{"status":false,"error":"expects one parameter"}`)
		return
	}
	d.add(w, ClientJob{Client: "sabnzbd", Name: r.FormValue("nzbname"), Category: r.FormValue("cat"), File: content},
		func(job ClientJob) { answer(w, map[string]any{"status": true, "nzo_ids": []string{job.ID}}) },
		func() { writeText(w, "application/json", `{"status": false, "nzo_ids": []}`) },
		func() { answerStatus(w, http.StatusForbidden, "API Key Incorrect") })
}

func (d *DownloadClients) listSABnzbd(w http.ResponseWriter, mode string) {
	d.askJobs("sabnzbd")
	slots := []map[string]any{}
	for _, job := range d.visible("sabnzbd", mode == "history") {
		if mode == "queue" {
			slots = append(slots, map[string]any{"nzo_id": job.ID, "filename": job.Name, "status": word(job, "Paused", "Downloading"), "priority": "Normal", "cat": job.Category, "mb": "2.00", "mbleft": fmt.Sprintf("%.2f", float64(job.left())/(1<<20))})
		} else {
			status := "Completed"
			if job.Failure != "" {
				status = "Failed"
			}
			slots = append(slots, map[string]any{"nzo_id": job.ID, "name": job.Name, "status": status, "category": job.Category, "bytes": 2 << 20, "storage": "/downloads/" + job.Name, "completed": 1798842251, "fail_message": job.Failure})
		}
	}
	answer(w, map[string]any{mode: map[string]any{"status": "Downloading", "paused": false, "noofslots": len(slots), "slots": slots}})
}

func (d *DownloadClients) callNZBGet(w http.ResponseWriter, method string, arguments []json.RawMessage, file []byte, ended func()) {
	result := func(value any) { answer(w, map[string]any{"version": "1.1", "result": value}) }
	switch method {
	case "version":
		result("26.3")
	case "config":
		d.categories("nzbget")
		result([]map[string]string{{"Name": "Category1.Name", "Value": ClientCategory}})
	case "status":
		result(map[string]any{"DownloadPaused": false})
	case "listgroups", "history":
		d.askJobs("nzbget")
		jobs := d.visible("nzbget", method == "history")
		entries := make([]map[string]any, 0, len(jobs))
		for _, job := range jobs {
			id := wholeNumber(job.ID)
			status := word(job, "PAUSED", "DOWNLOADING")
			if job.Finished {
				status = "SUCCESS/UNPACK"
			}
			if job.Failure != "" {
				status = "FAILURE/PAR"
			}
			entries = append(entries, map[string]any{
				"NZBID": id, "Kind": "NZB", "NZBName": job.Name, "Status": status, "Category": job.Category, "MaxPriority": 0, "DestDir": "/downloads/" + job.Name, "FinalDir": "",
				"FileSizeLo": 2 << 20, "FileSizeHi": 0, "RemainingSizeLo": job.left(), "RemainingSizeHi": 0, "ParStatus": "NONE", "UnpackStatus": "NONE", "DeleteStatus": "NONE", "HistoryTime": 1798842251,
			})
		}
		result(entries)
	case "editqueue":
		d.changeNZBGet(w, arguments, result)
	case "append":
		var name, category string
		if len(arguments) < 3 || json.Unmarshal(arguments[0], &name) != nil || string(arguments[1]) != `""` || json.Unmarshal(arguments[2], &category) != nil {
			http.Error(w, "wrong arguments", http.StatusBadRequest)
			return
		}
		d.add(w, ClientJob{Client: "nzbget", Name: strings.TrimSuffix(name, ".nzb"), Category: category, File: file, InBase64: true},
			func(job ClientJob) { result(wholeNumber(job.ID)) },
			func() {
				answer(w, map[string]any{"version": "1.1", "error": map[string]any{"name": "JSONRPCError", "code": 4, "message": "Invalid parameter"}})
			}, ended)
	default:
		http.Error(w, "not implemented", http.StatusNotImplemented)
	}
}

func (d *DownloadClients) addQBittorrent(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("torrents")
	if err != nil {
		answerStatus(w, http.StatusUnsupportedMediaType, "no torrent")
		return
	}
	content := readAll(file)
	hashes, err := downloader.TorrentHashes(core.DownloadAddition{File: content})
	if err != nil {
		answerStatus(w, http.StatusUnsupportedMediaType, "no torrent")
		return
	}
	if slices.ContainsFunc(d.Jobs("qbittorrent"), func(job ClientJob) bool { return job.ID == hashes.Two }) {
		answerStatus(w, http.StatusConflict, "Conflict")
		return
	}
	job := ClientJob{Client: "qbittorrent", ID: hashes.Two, Name: r.FormValue("rename"), Tags: r.FormValue("tags"), Category: r.FormValue("category"), File: content}
	d.add(w, job,
		func(job ClientJob) {
			answer(w, map[string]any{"added_torrent_ids": []string{job.ID}, "failure_count": 0, "pending_count": 0, "success_count": 1})
		},
		func() { answerStatus(w, http.StatusOK, "Fails.") },
		func() { answerStatus(w, http.StatusForbidden, "Forbidden") })
}

func (d *DownloadClients) listQBittorrent(w http.ResponseWriter, r *http.Request) {
	d.askJobs("qbittorrent")
	torrents := []map[string]any{}
	wanted := strings.Split(r.URL.Query().Get("hashes"), "|")
	offset := wholeNumber(r.URL.Query().Get("offset"))
	for _, job := range slices.Concat(d.visible("qbittorrent", false), d.visible("qbittorrent", true)) {
		if r.URL.Query().Has("hashes") && !slices.Contains(wanted, job.ID) {
			continue
		}
		state, left := word(job, "stoppedDL", "downloading"), job.left()
		if job.Finished {
			state, left = "uploading", 0
		}
		if job.Failure != "" {
			state = "error"
		}
		tracker := ""
		if bytes.Contains(job.File, []byte(trackerAddress)) {
			tracker = trackerAddress
		}
		var size any = 2 << 20
		if job.Broken {
			size = "two"
		}
		torrents = append(torrents, map[string]any{
			// The real one sends both with each torrent, and so the secret of a person too.
			"tracker": tracker, "magnet_uri": "magnet:?xt=urn:btmh:1220" + job.ID + "&tr=" + url.QueryEscape(tracker),
			"hash": job.ID, "infohash_v1": "", "infohash_v2": job.ID + strings.Repeat("0", 24), "name": job.Name, "state": state, "tags": job.Tags, "category": job.Category,
			"size": size, "amount_left": left, "content_path": "/downloads/" + job.Name, "save_path": "/downloads", "completion_on": 1798842251,
			"seeding_time": 111600, "ratio": 0.42, // 31 hours.
		})
	}
	answer(w, torrents[min(offset, len(torrents)):])
}

// categories runs at each question for the categories. Bloom asks for them in each check, and
// once more after it stored its intent.
func (d *DownloadClients) categories(kind string) {
	d.mu.Lock()
	run := d.before[kind]
	d.mu.Unlock()
	if run == nil || !run() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.before, kind)
}

func (d *DownloadClients) preferences() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return fmt.Sprintf(`{"merge_trackers":%t,"save_path":"/downloads","torrent_content_remove_option":"Delete"}`, d.merges)
}

// wholeNumber reads a number that Bloom or this stand-in wrote, or 0.
func wholeNumber(text string) int {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return value
}
