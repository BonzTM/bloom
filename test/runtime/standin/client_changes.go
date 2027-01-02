package standin

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// ChangeFault makes each following removal or pause at this kind fail, until it is "". AddCut and
// AddProxyAccepted do what was asked, and AddProxyRefused does not.
func (d *DownloadClients) ChangeFault(kind string, fault AddFault) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.changeFaults[kind] = fault
}

// Changes are the calls that removed or paused a job with this ID, or asked for it.
func (d *DownloadClients) Changes(kind, id string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(d.changes), func(call string) bool {
		return !strings.HasPrefix(call, kind+" ") || !strings.HasSuffix(call, " "+id)
	})
}

// BeforeList runs at each question for the jobs, until it returns true. Bloom reads a job again
// after it stored that it removes it, and before it does.
func (d *DownloadClients) BeforeList(kind string, run func() bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.listed[kind] = run
}

// askJobs holds no other call while the hook runs.
func (d *DownloadClients) askJobs(kind string) {
	d.mu.Lock()
	run := d.listed[kind]
	d.mu.Unlock()
	if run == nil || !run() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.listed, kind)
}

// change does something with a job. Done says whether the client found the job in this place.
func (d *DownloadClients) change(w http.ResponseWriter, kind, call, id string, does func(*ClientJob) (kept, done bool), answered func(done bool)) {
	d.mu.Lock()
	d.changes = append(d.changes, kind+" "+call+" "+id)
	fault, found := d.changeFaults[kind], false
	if fault != AddProxyRefused {
		kept := d.jobs[:0]
		for _, job := range d.jobs {
			stays := true
			if job.Client == kind && job.ID == id && !job.Hidden {
				stays, found = does(&job)
			}
			if stays || job.Stays {
				kept = append(kept, job)
			}
		}
		d.jobs = kept
	}
	run := take(d.taken, kind)
	d.mu.Unlock()
	run()
	switch fault {
	case AddCut:
		cut(w)
	case AddProxyAccepted, AddProxyRefused:
		http.Error(w, "<html><body>502 Bad Gateway</body></html>", http.StatusBadGateway)
	default:
		answered(found)
	}
}

// deleteSABnzbd takes one job out of the queue or the history. As the real one does, the history
// always says yes. The check fails when Bloom ever asks for the files.
func (d *DownloadClients) deleteSABnzbd(w http.ResponseWriter, r *http.Request, mode string) {
	call := mode + " delete"
	if r.FormValue("del_files") != "0" {
		call = mode + " delete with files"
	}
	id := r.FormValue("value")
	d.change(w, "sabnzbd", call, id,
		func(job *ClientJob) (kept, done bool) {
			here := job.Finished == (mode == "history")
			return !here, here
		},
		func(done bool) {
			answer(w, map[string]any{"status": done || mode == "history", "nzo_ids": []string{id}})
		})
}

func (d *DownloadClients) changeNZBGet(w http.ResponseWriter, arguments []json.RawMessage, result func(any)) {
	var command string
	var ids []int
	if len(arguments) != 4 || json.Unmarshal(arguments[0], &command) != nil || json.Unmarshal(arguments[3], &ids) != nil || len(ids) != 1 {
		http.Error(w, "wrong arguments", http.StatusBadRequest)
		return
	}
	d.change(w, "nzbget", command, strconv.Itoa(ids[0]), func(job *ClientJob) (kept, done bool) {
		switch {
		case command == "GroupPause" && !job.Finished:
			job.Paused = true
			return true, true
		case command == "HistoryFinalDelete" && job.Finished:
			return false, true
		default:
			return true, false
		}
	}, func(done bool) { result(done) })
}

// deleteQBittorrent says yes in each case, as the real one does.
func (d *DownloadClients) deleteQBittorrent(w http.ResponseWriter, r *http.Request) {
	call := "delete"
	if r.FormValue("deleteFiles") != "false" {
		call = "delete with files"
	}
	d.change(w, "qbittorrent", call, r.FormValue("hashes"),
		func(*ClientJob) (kept, done bool) { return false, true },
		func(bool) { answerStatus(w, http.StatusOK, "") })
}

// filesQBittorrent has one file for each torrent. Its name is the one of the torrent.
func (d *DownloadClients) filesQBittorrent(w http.ResponseWriter, r *http.Request) {
	files := []map[string]any{}
	for _, job := range d.Jobs("qbittorrent") {
		if job.ID == r.URL.Query().Get("hash") {
			files = append(files, map[string]any{"name": job.Name, "size": 2 << 20})
		}
	}
	answer(w, files)
}

// folderQBittorrent has the file of each torrent that is there. All are in one folder.
func (d *DownloadClients) folderQBittorrent(w http.ResponseWriter) {
	jobs := d.Jobs("qbittorrent")
	files := make([]string, 0, len(jobs))
	for _, job := range jobs {
		files = append(files, "/downloads/"+job.Name)
	}
	answer(w, files)
}
