//go:build runtime

package standin

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The clients take the file out of a call before its parser. What they keep must be the whole
// file, also with lines in it that look like the end of a part.
func TestClientsKeepTheWholeFile(t *testing.T) {
	d := &DownloadClients{faults: map[string]AddFault{}, taken: map[string]func(){}}
	for name, file := range map[string][]byte{"small": []byte(NZB), "with other lines": []byte("a\r\n--b\r\n\"c\"\r\n\r\n"), "the largest": LargestNZB()} {
		var form bytes.Buffer
		writer := multipart.NewWriter(&form)
		for field, value := range map[string]string{"apikey": ClientKey, "mode": "addfile", "cat": ClientCategory, "nzbname": name} {
			if err := writer.WriteField(field, value); err != nil {
				t.Fatal(err)
			}
		}
		part, err := writer.CreateFormFile("name", "x.nzb")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(file); err != nil || writer.Close() != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/sabnzbd/api", &form)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		d.answerSABnzbd(httptest.NewRecorder(), request, "5.2.1")

		call, err := json.Marshal(map[string]any{"method": "append", "params": []any{name + ".nzb", base64.StdEncoding.EncodeToString(file), ClientCategory}})
		if err != nil {
			t.Fatal(err)
		}
		request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/nzbget/jsonrpc", bytes.NewReader(call))
		request.SetBasicAuth(ClientUser, ClientPassword)
		d.answerNZBGet(httptest.NewRecorder(), request)

		for _, kind := range []string{"sabnzbd", "nzbget"} {
			jobs := d.Jobs(kind)
			last := jobs[len(jobs)-1]
			if kept, err := last.Content(); err != nil || last.Name != name || last.Category != ClientCategory || !bytes.Equal(kept, file) {
				t.Errorf("%s keeps %q in %q with %d bytes, want %d, %v", kind, last.Name, last.Category, len(kept), len(file), err)
			}
		}
	}
}

// A call without a file is read as it is.
func TestTakeFileWithoutOne(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", bytes.NewReader([]byte("mode=queue")))
	file, err := takeFile(request, "begin", "end")
	rest, readErr := io.ReadAll(request.Body)
	if err != nil || readErr != nil || file != nil || string(rest) != "mode=queue" {
		t.Errorf("the file %q, the rest %q, %v, %v", file, rest, err, readErr)
	}
}
