package http

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/importer"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const importTestServerID = "22222222-2222-4222-8222-222222222222"

type fakeImportManager struct {
	job              core.ImportJob
	jobs             []core.ImportJob
	err              error
	upload           string
	requested        string
	stagingID        string
	discarded        string
	uploadErr        error
	stageSeen        chan struct{}
	stageHasDeadline bool
}

func (f *fakeImportManager) CreatePlaybackReporting(_ context.Context, _, requested string) (core.ImportJob, error) {
	f.requested = requested
	return f.job, f.err
}

func (f *fakeImportManager) StageBloomExport(ctx context.Context, upload io.Reader) (string, error) {
	if f.uploadErr != nil {
		return "", f.uploadErr
	}
	_, f.stageHasDeadline = ctx.Deadline()
	f.stagingID = "44444444-4444-4444-8444-444444444444"
	if f.stageSeen != nil {
		close(f.stageSeen)
	}
	data, err := io.ReadAll(upload)
	f.upload = string(data)
	return f.stagingID, err
}

func (f *fakeImportManager) CreateBloomExport(_ context.Context, _, requested, stagingID string) (core.ImportJob, error) {
	f.requested = requested
	if stagingID != f.stagingID {
		return core.ImportJob{}, core.ErrInvalidArgument
	}
	return f.job, f.err
}

func (f *fakeImportManager) CreateStatisticsBackup(_ context.Context, _, requested, stagingID string) (core.ImportJob, error) {
	f.requested = requested
	if stagingID != f.stagingID {
		return core.ImportJob{}, core.ErrInvalidArgument
	}
	return f.job, f.err
}

func (f *fakeImportManager) DiscardBloomExport(_ context.Context, stagingID string) error {
	f.discarded = stagingID
	return nil
}

func (f *fakeImportManager) List(context.Context, core.ImportListQuery) ([]core.ImportJob, error) {
	return f.jobs, f.err
}

func (f *fakeImportManager) Get(context.Context, string) (core.ImportJob, error) {
	return f.job, f.err
}

func (f *fakeImportManager) Cancel(context.Context, string) (core.ImportJob, error) {
	return f.job, f.err
}

func TestCreatePlaybackReportingImportMatchesOpenAPI(t *testing.T) {
	server, manager, audit := importHandlerServer(t)
	body := `{"media_server_id":"` + importTestServerID + `","source":"playback_reporting"}`
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", body, core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusCreated || manager.requested != testRequestAccountID {
		t.Fatalf("create import = %d requested %q: %s", recorder.Code, manager.requested, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ImportJob")
	if event := audit.last(t); event.Action != "import.create" || event.Resource != "import:"+manager.job.ID {
		t.Fatalf("audit event = %+v", event)
	}
}

func TestCreateBloomExportRejectsBareJSONLAsDocumentedValidationFailure(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	manager.err = &core.InvalidArgumentError{
		Field: "file", Code: "invalid", Message: "must be a compressed Bloom ZIP with Deflate entries",
	}
	payload := "{\"id\":\"watch\"}\n"
	body, contentType := bloomMultipart(t, payload)
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.ContentLength = int64(len(body))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity || manager.upload != payload || !manager.stageHasDeadline ||
		manager.discarded != manager.stagingID {
		t.Fatalf("multipart import = %d upload %q: %s", recorder.Code, manager.upload, recorder.Body.String())
	}
	var response struct {
		Code   string `json:"code"`
		Fields []struct {
			Field, Code, Message string
		} `json:"fields"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || response.Code != codeValidationFailed ||
		len(response.Fields) != 1 || response.Fields[0].Field != "file" ||
		response.Fields[0].Message != "must be a compressed Bloom ZIP with Deflate entries" {
		t.Fatalf("bare JSONL validation response = %+v, %v", response, err)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ErrorResponse")
}

func TestCreateBloomExportAcceptsZipPartWithoutUsingFilename(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	payload := string(httpBloomArchive(t))
	body, contentType := bloomMultipartWithType(t, payload, "application/zip", "export.data")
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusCreated || manager.upload != payload {
		t.Fatalf("ZIP multipart import = %d upload %q: %s", recorder.Code, manager.upload, recorder.Body.String())
	}
}

func TestCreateStatisticsBackupImportMatchesMultipartContract(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	manager.job.Source = core.ImportSourceStatisticsBackup
	body, contentType := bloomMultipartForSource(
		t, `{"type":"table","table":"jf_libraries"}`+"\n", "statistics_backup", "backup.jsonl",
	)
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusCreated || manager.requested != testRequestAccountID {
		t.Fatalf("statistics backup import = %d requested %q: %s", recorder.Code, manager.requested, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ImportJob")
	schema := loadOpenAPI(t).validator.Components.Schemas["CreateStatisticsBackupImportRequest"].Value
	if err := schema.VisitJSON(map[string]any{
		"media_server_id": importTestServerID, "source": "statistics_backup", "file": "backup",
	}); err != nil {
		t.Fatalf("statistics backup multipart contract: %v", err)
	}
}

// AC-3 of specs/0001.
func TestCreateImportRefusesTheEarlierSourceName(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	body, contentType := bloomMultipartForSource(
		t, `{"type":"table","table":"jf_libraries"}`+"\n", "jellystat", "backup.jsonl",
	)
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity || manager.requested != "" {
		t.Fatalf("earlier source name = %d requested %q: %s", recorder.Code, manager.requested, recorder.Body.String())
	}
}

func TestCreateStatisticsBackupRejectsInvalidBackupAsDocumented422(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	manager.err = &core.InvalidArgumentError{
		Field: "file", Code: "invalid", Message: "must be a statistics JSONL backup",
	}
	body, contentType := bloomMultipartForSource(t, `{"id":"watch"}`+"\n", "statistics_backup", "backup.jsonl")
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid statistics backup import = %d: %s", recorder.Code, recorder.Body.String())
	}
	operation := loadOpenAPI(t).validator.Paths.Find("/api/v1/imports").Post
	if operation.Responses.Value("422") == nil {
		t.Fatal("create import does not document 422")
	}
}

func TestCreateBloomExportRejectsDuplicateAndUnknownParts(t *testing.T) {
	for _, partName := range []string{"source", "unexpected"} {
		t.Run(partName, func(t *testing.T) {
			server, manager, _ := importHandlerServer(t)
			body, contentType := bloomMultipartWithExtra(t, "{}\n", partName)
			request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
			request.Body = io.NopCloser(bytes.NewReader(body))
			request.Header.Set("Content-Type", contentType)
			recorder := httptest.NewRecorder()
			server.handleCreateImport(recorder, request)
			if recorder.Code != http.StatusUnprocessableEntity || manager.discarded != manager.stagingID {
				t.Fatalf("part %q = %d discarded %q: %s", partName, recorder.Code, manager.discarded, recorder.Body.String())
			}
		})
	}
}

func TestUnsupportedCreateMediaTypeEmitsFailureAudit(t *testing.T) {
	server, _, audit := importHandlerServer(t)
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Header.Set("Content-Type", "text/plain")
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("unsupported media type = %d", recorder.Code)
	}
	event := audit.last(t)
	if event.Action != "import.create" || event.Result != telemetry.AuditFailure {
		t.Fatalf("audit event = %+v", event)
	}
}

func TestListImportsMatchesOpenAPIAndRejectsBadCursor(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	manager.jobs = []core.ImportJob{manager.job}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/imports?page_size=50", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleListImports(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list imports = %d: %s", recorder.Code, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ImportsResponse")
	bad := requestWithAccount(t, http.MethodGet, "/api/v1/imports?cursor=bad", "", core.PermissionAdminSettings)
	badRecorder := httptest.NewRecorder()
	server.handleListImports(badRecorder, bad)
	if badRecorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad cursor = %d, want 422", badRecorder.Code)
	}
}

func TestGetAndCancelImportMatchOpenAPI(t *testing.T) {
	server, manager, audit := importHandlerServer(t)
	document := loadOpenAPI(t)
	get := requestWithAccount(t, http.MethodGet, "/api/v1/imports/"+manager.job.ID, "", core.PermissionAdminSettings)
	get.SetPathValue("id", manager.job.ID)
	getRecorder := httptest.NewRecorder()
	server.handleGetImport(getRecorder, get)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("get import = %d: %s", getRecorder.Code, getRecorder.Body.String())
	}
	assertJSONMatchesSchema(t, document, getRecorder.Body.Bytes(), "#/components/schemas/ImportJob")
	manager.job.State = core.ImportCancelled
	finished := manager.job.UpdatedAt.Add(time.Minute)
	manager.job.FinishedAt = &finished
	cancel := requestWithAccount(t, http.MethodPost, "/api/v1/imports/"+manager.job.ID+"/cancel", "", core.PermissionAdminSettings)
	cancel.SetPathValue("id", manager.job.ID)
	cancelRecorder := httptest.NewRecorder()
	server.handleCancelImport(cancelRecorder, cancel)
	if cancelRecorder.Code != http.StatusOK {
		t.Fatalf("cancel import = %d: %s", cancelRecorder.Code, cancelRecorder.Body.String())
	}
	assertJSONMatchesSchema(t, document, cancelRecorder.Body.Bytes(), "#/components/schemas/ImportJob")
	if event := audit.last(t); event.Action != "import.cancel" || event.Reason != "cancelled" {
		t.Fatalf("cancel audit = %+v", event)
	}
}

func TestCreateImportConflictUsesDocumentedCode(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	manager.err = core.ErrImportInProgress
	body := `{"media_server_id":"` + importTestServerID + `","source":"playback_reporting"}`
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", body, core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("conflict = %d: %s", recorder.Code, recorder.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || response["code"] != codeImportInProgress {
		t.Fatalf("conflict response = %v, %v", response, err)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ErrorResponse")
}

func TestCreateImportUnknownServerMatchesDocumented404(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	manager.err = core.ErrNotFound
	body := `{"media_server_id":"` + importTestServerID + `","source":"playback_reporting"}`
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", body, core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleCreateImport(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown server = %d: %s", recorder.Code, recorder.Body.String())
	}
	document := loadOpenAPI(t)
	if _, ok := document.Paths["/api/v1/imports"]["post"].Responses["404"]; !ok {
		t.Fatal("create import does not document 404")
	}
	assertJSONMatchesSchema(t, document, recorder.Body.Bytes(), "#/components/schemas/ErrorResponse")
}

func TestWatchExportZipMatchesContractAndImportCodec(t *testing.T) {
	server, manager, audit := importHandlerServer(t)
	manager.jobs = []core.ImportJob{manager.job}
	ended := time.Date(2026, 9, 25, 12, 1, 0, 0, time.UTC)
	server.playbackReader = &fakePlaybackReader{watches: []core.PlaybackWatch{exportHTTPWatch(ended)}}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleExportWatches(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/zip" ||
		!strings.HasPrefix(recorder.Header().Get("Content-Disposition"), `attachment; filename="bloom-export-`) {
		t.Fatalf("export = %d %q", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	entries := readExportZip(t, recorder.Body.Bytes())
	if strings.Join(entries.names, ",") != "manifest.json,watches.jsonl,imports.jsonl,summary.json" {
		t.Fatalf("zip entries = %v", entries.names)
	}
	for _, name := range entries.names {
		if entries.methods[name] != zip.Deflate || entries.flags[name]&0x8 == 0 {
			t.Fatalf("%s method=%d flags=%#x, want Deflate data descriptor",
				name, entries.methods[name], entries.flags[name])
		}
	}
	assertExportAcceptedByImporter(t, recorder.Body.Bytes())
	document := loadOpenAPI(t)
	assertJSONContract(t, document, "#/components/schemas/WatchExportManifest", entries.data["manifest.json"])
	watchLine := bytes.TrimSpace(entries.data["watches.jsonl"])
	assertJSONContract(t, document, "#/components/schemas/WatchExportRecord", watchLine)
	if record, err := importer.DecodeWatchJSONL(watchLine); err != nil || record.RecordID == "" {
		t.Fatalf("import exported watch = %+v, %v", record, err)
	}
	assertJSONContract(t, document, "#/components/schemas/ImportJob", bytes.TrimSpace(entries.data["imports.jsonl"]))
	assertJSONContract(t, document, "#/components/schemas/WatchExportSummary", entries.data["summary.json"])
	var summary watchExportSummary
	if err := json.Unmarshal(entries.data["summary.json"], &summary); err != nil ||
		summary.WatchesBytes != int64(len(entries.data["watches.jsonl"])) ||
		summary.ImportsBytes != int64(len(entries.data["imports.jsonl"])) {
		t.Fatalf("export summary sizes = %+v, %v", summary, err)
	}
	event := audit.last(t)
	if event.Actor != testRequestAccountID || event.Action != "watch.export" || event.Resource != "watches" ||
		event.Result != telemetry.AuditSuccess || event.RequestID != "request-1" || event.Source == "" {
		t.Fatalf("export audit = %+v", event)
	}
}

func TestHighlyRepetitiveWatchExportImports(t *testing.T) {
	const records = 2_000
	server, _, _ := importHandlerServer(t)
	server.playbackReader = &repetitiveExportPlaybackReader{
		records: records, first: time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC),
	}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleExportWatches(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("export = %d: %s", recorder.Code, recorder.Body.String())
	}
	ratio := exportEntryCompressionRatio(t, recorder.Body.Bytes(), "watches.jsonl")
	if ratio <= 24 {
		t.Fatalf("repetitive export ratio = %.2f:1, want greater than 24:1", ratio)
	}
	assertExportAcceptedByImporter(t, recorder.Body.Bytes())
	lines := bytes.Split(bytes.TrimSpace(readExportZip(t, recorder.Body.Bytes()).data["watches.jsonl"]), []byte{'\n'})
	if len(lines) != records {
		t.Fatalf("importable watch records = %d, want %d", len(lines), records)
	}
	for index, line := range lines {
		if _, err := importer.DecodeWatchJSONL(line); err != nil {
			t.Fatalf("decode exported watch %d: %v", index, err)
		}
	}
	t.Logf("repetitive exporter-to-importer ratio: %.2f:1", ratio)
}

type repetitiveExportPlaybackReader struct {
	records int
	first   time.Time
}

func (*repetitiveExportPlaybackReader) GetWatch(context.Context, string) (core.PlaybackWatch, error) {
	return core.PlaybackWatch{}, core.ErrNotFound
}

func (*repetitiveExportPlaybackReader) ListWatchPositions(
	context.Context, string,
) ([]core.PlaybackPosition, error) {
	return nil, nil
}

func (r *repetitiveExportPlaybackReader) ListWatches(
	ctx context.Context, query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := 0
	if !query.BeforeStartedAt.IsZero() {
		start = int(r.first.Sub(query.BeforeStartedAt)/time.Second) + 1
	}
	end := min(start+query.PageSize, r.records)
	page := make([]core.PlaybackWatch, 0, max(0, end-start))
	for index := start; index < end; index++ {
		page = append(page, worstCaseWatch(index, r.first.Add(-time.Duration(index)*time.Second)))
	}
	return page, nil
}

func exportEntryCompressionRatio(t *testing.T, payload []byte, name string) float64 {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("open export: %v", err)
	}
	for _, entry := range archive.File {
		if entry.Name == name {
			return float64(entry.UncompressedSize64) / float64(entry.CompressedSize64)
		}
	}
	t.Fatalf("export has no %s", name)
	return 0
}

func TestMaxImportDecompressionRatioCoversWorstCaseBloomExport(t *testing.T) {
	const records = 10_000
	watchesUncompressed, watchesCompressed := measureExportEntryCompression(
		t, "watches.jsonl", records,
	)
	importsUncompressed, importsCompressed := measureExportEntryCompression(
		t, "imports.jsonl", records,
	)
	assertCompressionMargin(t, "watches.jsonl", watchesUncompressed, watchesCompressed)
	assertCompressionMargin(t, "imports.jsonl", importsUncompressed, importsCompressed)
}

func measureExportEntryCompression(
	t *testing.T, name string, records int,
) (uint64, uint64) {
	t.Helper()
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	entry, err := createZipEntry(archive, name, time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	for index := range records {
		if encodeErr := encodeMeasuredExportRecord(entry, name, index); encodeErr != nil {
			t.Fatalf("encode %s record %d: %v", name, index, encodeErr)
		}
	}
	if closeErr := archive.Close(); closeErr != nil {
		t.Fatalf("close %s measurement: %v", name, closeErr)
	}
	reader, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil || len(reader.File) != 1 {
		t.Fatalf("open %s measurement: entries %d, %v", name, len(reader.File), err)
	}
	return reader.File[0].UncompressedSize64, reader.File[0].CompressedSize64
}

func encodeMeasuredExportRecord(writer io.Writer, name string, index int) error {
	switch name {
	case "watches.jsonl":
		return encodeWorstCaseWatch(writer, index)
	case "imports.jsonl":
		return encodeWorstCaseImport(writer, index)
	default:
		return fmt.Errorf("unsupported measured export entry %q", name)
	}
}

func assertCompressionMargin(t *testing.T, name string, uncompressed, compressed uint64) {
	t.Helper()
	if compressed == 0 {
		t.Fatalf("%s compressed to zero bytes", name)
	}
	t.Logf("%s worst-case export ratio: %.2f:1 (%d/%d)",
		name, float64(uncompressed)/float64(compressed), uncompressed, compressed)
	if uncompressed*4 > compressed*uint64(core.MaxImportDecompressionRatio) {
		t.Fatalf("%s ratio lacks 4x margin under limit %d:1", name, core.MaxImportDecompressionRatio)
	}
	if core.MaxImportDecompressionRatio > 1000 {
		t.Fatalf("decompression ratio limit = %d, want no more than 1000", core.MaxImportDecompressionRatio)
	}
}

func encodeWorstCaseWatch(writer io.Writer, index int) error {
	started := time.Date(2026, 9, 25, 12, 0, 0, index*1000, time.UTC)
	return importer.EncodeWatchJSONL(writer, worstCaseWatch(index, started))
}

func worstCaseWatch(index int, started time.Time) core.PlaybackWatch {
	ended := started.Add(45 * time.Minute)
	runtime := 50 * time.Minute
	season, episode := int32(1), int32(1)
	direct := true
	return core.PlaybackWatch{
		ID: fmt.Sprintf("33333333-3333-4333-8333-%012d", index), MediaServerID: importTestServerID,
		MediaServerName: "Repeated Jellyfin", MediaUserID: "repeated-user", Username: "Repeated User",
		DeviceID: "repeated-device", DeviceName: "Repeated Device", Client: "Repeated Client",
		ItemID: "repeated-item", ItemName: "Repeated Item", ItemType: "Episode",
		SeriesID: "44444444-4444-4444-8444-444444444444", SeriesName: "Repeated Series",
		LibraryID: "55555555-5555-4555-8555-555555555555", LibraryName: "Repeated Library",
		SeasonNumber: &season, EpisodeNumber: &episode, PlayMethod: core.PlayMethodTranscode,
		Stream: &core.StreamDetails{
			Container: "mkv", VideoCodec: "hevc", AudioCodec: "truehd", Bitrate: 12_000_000,
			Width: 3840, Height: 2160, Framerate: 23.98, AudioChannels: 8,
			IsVideoDirect: &direct, IsAudioDirect: &direct,
			TranscodeReasons: []string{"ContainerNotSupported", "AudioCodecNotSupported"},
		},
		State: core.WatchStopped, StartedAt: started, LastSeenAt: ended, EndedAt: &ended,
		ActiveTime: 45 * time.Minute, LastPosition: 45 * time.Minute, Runtime: &runtime,
		Source: core.WatchSourceImport, ImportSource: core.ImportSourceStatisticsBackup,
		ImportRecordID:       fmt.Sprintf("repeated-import-%012d", index),
		ImportOriginRecordID: fmt.Sprintf("origin-%012d", index),
	}
}

func encodeWorstCaseImport(writer io.Writer, index int) error {
	created := time.Date(2026, 9, 25, 12, 0, 0, index*1000, time.UTC)
	started, finished := created.Add(time.Second), created.Add(2*time.Second)
	job := core.ImportJob{
		ID: fmt.Sprintf("66666666-6666-4666-8666-%012d", index), MediaServerID: importTestServerID,
		RequestedBy: testRequestAccountID, Source: core.ImportSourcePlaybackReporting,
		State: core.ImportCompleted, Read: 500, Imported: 500,
		CreatedAt: created, UpdatedAt: finished, StartedAt: &started, FinishedAt: &finished,
	}
	return encodeImportJSONL(writer, job)
}

func TestWatchExportFullRouteRefreshesSessionAndSetsStreamingHeaders(t *testing.T) {
	harness := newAuthHarness(t, nil)
	harness.playback.watches = []core.PlaybackWatch{
		exportHTTPWatch(time.Date(2026, 9, 25, 12, 1, 0, 0, time.UTC)),
	}
	cookie := sessionCookie(t, harness.login(t, "alice", "secret-password"))
	response := harness.request(t, http.MethodGet, "/api/v1/exports/watches", "", cookie)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("full-route export = %d %q: %s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
	if response.Header().Get("Set-Cookie") == "" || !strings.Contains(response.Header().Get("Vary"), "Cookie") {
		t.Fatalf("session headers = Set-Cookie %q Vary %q", response.Header().Get("Set-Cookie"), response.Header().Get("Vary"))
	}
	refreshed := sessionCookie(t, response)
	if refreshed.Value != cookie.Value || !refreshed.Secure || !refreshed.HttpOnly || refreshed.SameSite != http.SameSiteLaxMode {
		t.Fatalf("refreshed session cookie = %+v", refreshed)
	}
	assertExportSecurityHeaders(t, response)
	readExportZip(t, response.Body.Bytes())
}

func TestWatchExportFullRouteRejectsMalformedAndRevokedSessions(t *testing.T) {
	tests := map[string]func(*testing.T, authHarness) *http.Cookie{
		"malformed": malformedExportSession,
		"revoked":   revokedExportSession,
	}
	for name, session := range tests {
		t.Run(name, func(t *testing.T) {
			harness := newAuthHarness(t, nil)
			response := harness.request(t, http.MethodGet, "/api/v1/exports/watches", "", session(t, harness))
			if response.Code != http.StatusUnauthorized ||
				!strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("%s session = %d %q: %s", name, response.Code, response.Header().Get("Content-Type"), response.Body.String())
			}
			if response.Header().Get("Set-Cookie") == "" || !strings.Contains(response.Header().Get("Vary"), "Cookie") {
				t.Fatalf("%s session headers = %v", name, response.Header())
			}
			if cleared := sessionCookie(t, response); cleared.MaxAge >= 0 {
				t.Fatalf("%s session cookie was not expired: %+v", name, cleared)
			}
			assertExportSecurityHeaders(t, response)
		})
	}
}

func TestWatchExportFullRouteRejectsMissingPermissionBeforeStreaming(t *testing.T) {
	harness := newAuthHarness(t, nil)
	cookie := sessionCookie(t, harness.login(t, "alice", "secret-password"))
	harness.authorization.mu.Lock()
	harness.authorization.permissions[testRequestAccountID] = nil
	harness.authorization.mu.Unlock()
	response := harness.request(t, http.MethodGet, "/api/v1/exports/watches", "", cookie)
	if response.Code != http.StatusForbidden ||
		!strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") ||
		strings.Contains(response.Body.String(), "PK") {
		t.Fatalf("authorization failure = %d %q: %s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
	assertExportSecurityHeaders(t, response)
}

func TestWatchExportFullRouteAnswersWhenOnlyTheSessionRenewalFails(t *testing.T) {
	harness := newAuthHarness(t, nil)
	cookie := sessionCookie(t, harness.login(t, "alice", "secret-password"))
	harness.sessionStore.mu.Lock()
	harness.sessionStore.commitErr = errors.New("session store unavailable")
	harness.sessionStore.mu.Unlock()
	request := exportRouteRequest(cookie)
	recorder := httptest.NewRecorder()
	recovered := capturePanic(func() { harness.h.ServeHTTP(recorder, request) })
	if recovered != nil || recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("session renewal failure = panic %v status %d type %q",
			recovered, recorder.Code, recorder.Header().Get("Content-Type"))
	}
	if _, err := zip.NewReader(bytes.NewReader(recorder.Body.Bytes()), int64(recorder.Body.Len())); err != nil {
		t.Fatalf("export after a session renewal failure is not a readable ZIP archive: %v", err)
	}
	assertExportSecurityHeaders(t, recorder)
	if event := harness.audit.last(t); event.Action != "watch.export" || event.Result != telemetry.AuditSuccess {
		t.Fatalf("session renewal failure audit = %+v", event)
	}
	if !strings.Contains(harness.logs.String(), "renew session idle expiry failed") {
		t.Fatalf("the failed renewal is not in the log: %q", harness.logs.String())
	}
}

func TestWatchExportFullRouteAbortsUnexpectedPanicAfterCommit(t *testing.T) {
	harness := newAuthHarness(t, nil)
	harness.server.playbackReader = &panicAfterCommittedExportReader{watches: exportTimeoutWatches(exportBatchSize + 1)}
	cookie := sessionCookie(t, harness.login(t, "alice", "secret-password"))
	recorder := httptest.NewRecorder()
	recovered := capturePanic(func() { harness.h.ServeHTTP(recorder, exportRouteRequest(cookie)) })
	abortErr, ok := recovered.(error)
	if !ok || !errors.Is(abortErr, http.ErrAbortHandler) || recorder.Code != http.StatusOK ||
		strings.Contains(recorder.Body.String(), `"code":"internal_error"`) {
		t.Fatalf("post-commit panic = %v status %d body bytes %d", recovered, recorder.Code, recorder.Body.Len())
	}
	if _, err := zip.NewReader(bytes.NewReader(recorder.Body.Bytes()), int64(recorder.Body.Len())); err == nil {
		t.Fatal("post-commit panic produced a readable ZIP archive")
	}
	if !strings.Contains(harness.logs.String(), "panic after response committed") ||
		strings.Contains(harness.logs.String(), "secret-export-panic") {
		t.Fatalf("post-commit panic log = %q", harness.logs.String())
	}
}

func malformedExportSession(t *testing.T, harness authHarness) *http.Cookie {
	t.Helper()
	token := "malformed-export-session"
	if err := harness.sessions.Store.Commit(hashedSessionToken(token), []byte("bad"), futureSessionInstant()); err != nil {
		t.Fatalf("seed malformed export session: %v", err)
	}
	return &http.Cookie{Name: sessionCookieName, Value: token}
}

func revokedExportSession(t *testing.T, harness authHarness) *http.Cookie {
	t.Helper()
	cookie := sessionCookie(t, harness.login(t, "alice", "secret-password"))
	if err := harness.sessions.Store.Delete(hashedSessionToken(cookie.Value)); err != nil {
		t.Fatalf("revoke export session: %v", err)
	}
	return cookie
}

func exportRouteRequest(cookie *http.Cookie) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "https://bloom.test/api/v1/exports/watches", nil)
	request.RemoteAddr = "192.0.2.10:4321"
	request.Header.Set("X-Request-ID", "request-1")
	request.AddCookie(cookie)
	return request
}

func assertExportSecurityHeaders(t *testing.T, response interface{ Header() http.Header }) {
	t.Helper()
	header := response.Header()
	if header.Get("X-Content-Type-Options") != "nosniff" || header.Get("X-Frame-Options") != "DENY" ||
		header.Get("Referrer-Policy") == "" || header.Get("Content-Security-Policy") == "" ||
		header.Get("Cache-Control") != "no-store" || header.Get("X-Request-ID") == "" {
		t.Fatalf("security headers = %v", header)
	}
}

type panicAfterCommittedExportReader struct {
	watches []core.PlaybackWatch
	calls   int
}

func (*panicAfterCommittedExportReader) GetWatch(context.Context, string) (core.PlaybackWatch, error) {
	return core.PlaybackWatch{}, core.ErrNotFound
}

func (r *panicAfterCommittedExportReader) ListWatches(context.Context, core.PlaybackQuery) ([]core.PlaybackWatch, error) {
	r.calls++
	if r.calls > 1 {
		panic("secret-export-panic")
	}
	return r.watches, nil
}

func (*panicAfterCommittedExportReader) ListWatchPositions(context.Context, string) ([]core.PlaybackPosition, error) {
	return nil, nil
}

type exportImportStore struct {
	chunks map[int64][]byte
	info   core.ImportUploadInfo
	job    core.ImportJob
}

func (*exportImportStore) CreateImport(context.Context, core.ImportJob) error { return nil }

func (s *exportImportStore) CreateUploadedImport(_ context.Context, job core.ImportJob, _ string) error {
	s.job = job
	return nil
}

func (*exportImportStore) ListImports(context.Context, core.ImportListQuery) ([]core.ImportJob, error) {
	return nil, nil
}

func (*exportImportStore) GetImport(context.Context, string) (core.ImportJob, error) {
	return core.ImportJob{}, core.ErrNotFound
}

func (*exportImportStore) CancelImport(context.Context, string, time.Time) (core.ImportJob, error) {
	return core.ImportJob{}, core.ErrNotFound
}

func (*exportImportStore) ClaimImport(context.Context, core.ImportLease, time.Time) (core.ImportJob, error) {
	return core.ImportJob{}, core.ErrNotFound
}

func (*exportImportStore) RenewImportLease(context.Context, string, core.ImportLease, time.Time) error {
	return core.ErrNotFound
}

func (*exportImportStore) CommitImportBatch(context.Context, core.ImportBatch) (core.ImportBatchResult, error) {
	return core.ImportBatchResult{}, core.ErrNotFound
}

func (*exportImportStore) FinishImport(context.Context, string, string, core.ImportState, string, time.Time) error {
	return core.ErrNotFound
}

func (s *exportImportStore) WriteImportUploadChunks(_ context.Context, chunks []core.ImportUploadChunk) error {
	for _, chunk := range chunks {
		s.info.ID = chunk.ID
		s.info.Size += int64(len(chunk.Bytes))
		s.info.ChunkCount++
		s.chunks[chunk.Index] = bytes.Clone(chunk.Bytes)
	}
	return nil
}

func (s *exportImportStore) ImportUploadInfo(context.Context, string) (core.ImportUploadInfo, error) {
	return s.info, nil
}

func (s *exportImportStore) ReadImportUploadChunk(_ context.Context, _ string, index int64) ([]byte, error) {
	return bytes.Clone(s.chunks[index]), nil
}

func (s *exportImportStore) DeleteImportUpload(context.Context, string) error { return nil }

func (*exportImportStore) DeleteOrphanImportUploads(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

type exportImportClock struct{ now time.Time }

func (c exportImportClock) Now() time.Time { return c.now }

type exportImportServer struct{}

func (exportImportServer) Get(context.Context, string) (core.MediaServerConnection, error) {
	return core.MediaServerConnection{}, nil
}

func assertExportAcceptedByImporter(t *testing.T, payload []byte) {
	t.Helper()
	store := &exportImportStore{chunks: make(map[int64][]byte)}
	staging, err := importer.NewStaging(store, time.Minute)
	if err != nil {
		t.Fatalf("NewStaging: %v", err)
	}
	service, err := importer.NewService(
		store, exportImportServer{}, exportImportClock{
			now: time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC),
		}, staging, slog.New(slog.DiscardHandler),
	)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	id, err := service.StageBloomExport(t.Context(), bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("StageBloomExport: %v", err)
	}
	job, err := service.CreateBloomExport(t.Context(), importTestServerID, testRequestAccountID, id)
	if err != nil || job.ID == "" || store.job.ID != job.ID {
		t.Fatalf("CreateBloomExport = %+v, stored %+v, %v", job, store.job, err)
	}
}

func TestWatchExportValidationFailureIsAuditedWithoutQueryData(t *testing.T) {
	server, _, audit := importHandlerServer(t)
	request := requestWithAccount(t, http.MethodGet,
		"/api/v1/exports/watches?limit=1&cursor=sensitive", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleExportWatches(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid export = %d: %s", recorder.Code, recorder.Body.String())
	}
	event := audit.last(t)
	if event.Actor != testRequestAccountID || event.Action != "watch.export" || event.Resource != "watches" ||
		event.Result != telemetry.AuditFailure || event.Reason != "invalid" || event.RequestID != "request-1" ||
		event.Source == "" || strings.Contains(event.Resource, "sensitive") {
		t.Fatalf("export failure audit = %+v", event)
	}
}

func TestWatchExportOpenAPIOnlyDocumentsMediaServerFilter(t *testing.T) {
	operation := loadOpenAPI(t).validator.Paths.Find("/api/v1/exports/watches").Get
	if len(operation.Parameters) != 1 || operation.Parameters[0].Value.Name != "media_server_id" {
		t.Fatalf("export parameters = %+v, want only media_server_id", operation.Parameters)
	}
	response := operation.Responses.Value("200").Value
	if response.Content.Get("application/zip") == nil || response.Headers["X-Next-Cursor"] != nil ||
		response.Headers["Set-Cookie"] == nil || response.Headers["Vary"] == nil {
		t.Fatalf("export response does not match ZIP contract: %+v", response)
	}
}

func TestWatchExportFirstQueryFailureReturnsDocumented500(t *testing.T) {
	server, _, audit := importHandlerServer(t)
	server.playbackReader = &fakePlaybackReader{err: errors.New("database unavailable")}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleExportWatches(recorder, request)
	if recorder.Code != http.StatusInternalServerError ||
		!strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("first query failure = %d %q: %s", recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ErrorResponse")
	if event := audit.last(t); event.Result != telemetry.AuditFailure || event.Reason != "failed" {
		t.Fatalf("failure audit = %+v", event)
	}
}

func TestWatchExportFirstImportQueryFailureReturnsDocumented500(t *testing.T) {
	server, manager, audit := importHandlerServer(t)
	server.playbackReader = &fakePlaybackReader{}
	manager.err = errors.New("database unavailable")
	request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	server.handleExportWatches(recorder, request)
	if recorder.Code != http.StatusInternalServerError ||
		!strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("first import query failure = %d %q: %s",
			recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ErrorResponse")
	if event := audit.last(t); event.Result != telemetry.AuditFailure || event.Reason != "failed" {
		t.Fatalf("failure audit = %+v", event)
	}
}

func TestWatchExportMidstreamFailureAbortsTransfer(t *testing.T) {
	server, _, audit := importHandlerServer(t)
	watches := make([]core.PlaybackWatch, exportBatchSize+1)
	ended := time.Date(2026, 9, 25, 12, 1, 0, 0, time.UTC)
	for index := range watches {
		watches[index] = exportHTTPWatch(ended.Add(-time.Duration(index) * time.Minute))
	}
	server.playbackReader = &fakePlaybackReader{
		watches: watches, errorsByCall: []error{nil, errors.New("database unavailable")},
	}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
	recorder := httptest.NewRecorder()
	handler := recoverMiddleware(server.logger)(http.HandlerFunc(server.handleExportWatches))
	recovered := capturePanic(func() { handler.ServeHTTP(recorder, request) })
	abortErr, ok := recovered.(error)
	if !ok || !errors.Is(abortErr, http.ErrAbortHandler) || recorder.Code != http.StatusOK ||
		recorder.Header().Get("X-Next-Cursor") != "" {
		t.Fatalf("midstream failure = panic %v status %d", recovered, recorder.Code)
	}
	if _, err := zip.NewReader(bytes.NewReader(recorder.Body.Bytes()), int64(recorder.Body.Len())); err == nil {
		t.Fatal("midstream failure produced a readable ZIP archive")
	}
	if event := audit.last(t); event.Result != telemetry.AuditFailure || event.Reason != "failed" {
		t.Fatalf("failure audit = %+v", event)
	}
}

func TestWatchExportTransferTimeoutBoundsDatabasePages(t *testing.T) {
	tests := []struct {
		name       string
		blockOn    int
		watchCount int
		status     int
		wantAbort  bool
	}{
		{name: "first page", blockOn: 1, status: http.StatusServiceUnavailable},
		{name: "later page", blockOn: 2, watchCount: exportBatchSize + 1, status: http.StatusOK, wantAbort: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server, _, _ := importHandlerServer(t)
			server.importTransferTimeout = 25 * time.Millisecond
			reader := &blockingExportPlaybackReader{
				watches: exportTimeoutWatches(test.watchCount), blockOnCall: test.blockOn, release: make(chan struct{}),
			}
			server.playbackReader = reader
			request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
			recorder := httptest.NewRecorder()
			started := time.Now()
			done := make(chan any, 1)
			go func() {
				done <- capturePanic(func() { server.handleExportWatches(recorder, request) })
			}()
			timer := time.NewTimer(500 * time.Millisecond)
			defer timer.Stop()
			var recovered any
			select {
			case recovered = <-done:
				close(reader.release)
			case <-timer.C:
				close(reader.release)
				t.Fatal("watch export did not stop at the transfer timeout")
			}
			if elapsed := time.Since(started); elapsed > server.importTransferTimeout+100*time.Millisecond {
				t.Fatalf("watch export stopped after %s, want transfer timeout %s", elapsed, server.importTransferTimeout)
			}
			if recorder.Code != test.status || reader.calls != test.blockOn || !reader.deadlineSeen {
				t.Fatalf("timed export = status %d calls %d deadline %t", recorder.Code, reader.calls, reader.deadlineSeen)
			}
			if reader.deadline.After(started.Add(server.importTransferTimeout + 10*time.Millisecond)) {
				t.Fatalf("database deadline = %s, want no later than transfer timeout", reader.deadline.Sub(started))
			}
			abortErr, aborted := recovered.(error)
			if test.wantAbort != (aborted && errors.Is(abortErr, http.ErrAbortHandler)) {
				t.Fatalf("timed export panic = %v, want abort %t", recovered, test.wantAbort)
			}
		})
	}
}

type blockingExportPlaybackReader struct {
	watches      []core.PlaybackWatch
	release      chan struct{}
	blockOnCall  int
	calls        int
	deadline     time.Time
	deadlineSeen bool
}

func (*blockingExportPlaybackReader) GetWatch(
	context.Context, string,
) (core.PlaybackWatch, error) {
	return core.PlaybackWatch{}, core.ErrNotFound
}

func (r *blockingExportPlaybackReader) ListWatches(
	ctx context.Context, _ core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	r.calls++
	if r.calls != r.blockOnCall {
		return r.watches, nil
	}
	r.deadline, r.deadlineSeen = ctx.Deadline()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.release:
		return nil, errors.New("export query released before its context ended")
	}
}

func (*blockingExportPlaybackReader) ListWatchPositions(
	context.Context, string,
) ([]core.PlaybackPosition, error) {
	return nil, nil
}

func exportTimeoutWatches(count int) []core.PlaybackWatch {
	ended := time.Date(2026, 9, 25, 12, 1, 0, 0, time.UTC)
	watches := make([]core.PlaybackWatch, count)
	for index := range count {
		watches[index] = exportHTTPWatch(ended.Add(-time.Duration(index) * time.Minute))
		watches[index].ID = fmt.Sprintf("33333333-3333-4333-8333-%012d", index)
	}
	return watches
}

func capturePanic(call func()) any {
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		call()
	}()
	return recovered
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline, writeDeadline time.Time
	writeDelay                  time.Duration
}

func (r *deadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.readDeadline = deadline
	return nil
}

func (r *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.writeDeadline = deadline
	return nil
}

func (r *deadlineRecorder) Write(data []byte) (int, error) {
	time.Sleep(r.writeDelay)
	if !r.writeDeadline.IsZero() && time.Now().After(r.writeDeadline) {
		return 0, context.DeadlineExceeded
	}
	return r.ResponseRecorder.Write(data)
}

type slowDeadlineBody struct {
	reader   io.Reader
	deadline *time.Time
}

func (r slowDeadlineBody) Read(data []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	if time.Now().After(*r.deadline) {
		return 0, context.DeadlineExceeded
	}
	return r.reader.Read(data)
}

func (slowDeadlineBody) Close() error { return nil }

func TestCreateBloomExportExtendsDeadlineForSlowReader(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	server.importTransferTimeout = 30 * time.Second
	body, contentType := bloomMultipart(t, "{}\n")
	recorder := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder(), readDeadline: time.Now().Add(time.Millisecond)}
	request := requestWithAccount(t, http.MethodPost, "/api/v1/imports", "", core.PermissionAdminSettings)
	request.Body = slowDeadlineBody{reader: bytes.NewReader(body), deadline: &recorder.readDeadline}
	request.Header.Set("Content-Type", contentType)
	handler := loggingMiddleware(server.logger, telemetry.NopMetrics{})(http.HandlerFunc(server.handleCreateImport))
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated || manager.upload != "{}\n" ||
		time.Until(recorder.readDeadline) < time.Second || time.Until(recorder.writeDeadline) < time.Second {
		t.Fatalf(
			"slow upload = %d read deadline %s write deadline %s body %q",
			recorder.Code, time.Until(recorder.readDeadline), time.Until(recorder.writeDeadline), manager.upload,
		)
	}
}

func TestCreateBloomExportExtendsWriteDeadlineForSlowBody(t *testing.T) {
	server, manager, _ := importHandlerServer(t)
	server.importTransferTimeout = 2 * time.Second
	manager.stageSeen = make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), accountKey, core.Account{ID: testRequestAccountID})
		ctx = context.WithValue(ctx, requestIDKey, "request-1")
		server.handleCreateImport(w, r.WithContext(ctx))
	})
	client := newPipeHTTPClient(t, handler, 20*time.Millisecond)
	bodyReader, bodyWriter := io.Pipe()
	multipartWriter := multipart.NewWriter(bodyWriter)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://bloom.test/imports", bodyReader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	request.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	releaseUpload := make(chan struct{})
	writeDone := make(chan error, 1)
	go writeSlowMultipart(releaseUpload, bodyWriter, multipartWriter, writeDone)
	responseDone := make(chan struct {
		response *http.Response
		err      error
	}, 1)
	go func() {
		response, requestErr := client.Do(request)
		responseDone <- struct {
			response *http.Response
			err      error
		}{response: response, err: requestErr}
	}()
	<-manager.stageSeen
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	<-timer.C
	close(releaseUpload)
	if err := <-writeDone; err != nil {
		t.Fatalf("write multipart: %v", err)
	}
	result := <-responseDone
	if result.err != nil {
		t.Fatalf("slow upload request: %v", result.err)
	}
	defer result.response.Body.Close()
	if result.response.StatusCode != http.StatusCreated {
		t.Fatalf("slow upload status = %d, want %d", result.response.StatusCode, http.StatusCreated)
	}
}

func newPipeHTTPClient(t *testing.T, handler http.Handler, writeTimeout time.Duration) *http.Client {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	listener := newSingleConnListener(serverConn)
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: time.Second, WriteTimeout: writeTimeout,
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	var dialOnce sync.Once
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		var connection net.Conn
		dialOnce.Do(func() { connection = clientConn })
		if connection == nil {
			return nil, errors.New("test connection already used")
		}
		return connection, nil
	}}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		_ = server.Close()
		if err := <-serveDone; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve error = %v, want http.ErrServerClosed", err)
		}
	})
	return &http.Client{Transport: transport}
}

type singleConnListener struct {
	conn      net.Conn
	closed    chan struct{}
	mu        sync.Mutex
	closeOnce sync.Once
}

func newSingleConnListener(conn net.Conn) *singleConnListener {
	return &singleConnListener{conn: conn, closed: make(chan struct{})}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.conn != nil {
		connection := l.conn
		l.conn = nil
		l.mu.Unlock()
		return connection, nil
	}
	l.mu.Unlock()
	<-l.closed
	return nil, net.ErrClosed
}

func (l *singleConnListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return nil
}

func (*singleConnListener) Addr() net.Addr { return testAddr("pipe") }

type testAddr string

func (a testAddr) Network() string { return string(a) }
func (a testAddr) String() string  { return string(a) }

func writeSlowMultipart(
	release <-chan struct{}, body *io.PipeWriter, writer *multipart.Writer, done chan<- error,
) {
	err := writer.WriteField("media_server_id", importTestServerID)
	if err == nil {
		err = writer.WriteField("source", "bloom_export")
	}
	var part io.Writer
	if err == nil {
		header := make(textproto.MIMEHeader)
		header["Content-Disposition"] = []string{`form-data; name="file"; filename="watches.jsonl"`}
		header["Content-Type"] = []string{"application/x-ndjson"}
		part, err = writer.CreatePart(header)
	}
	if err == nil {
		<-release
		_, err = io.WriteString(part, "{}\n")
	}
	if err == nil {
		err = writer.Close()
	}
	if closeErr := body.CloseWithError(err); err == nil {
		err = closeErr
	}
	done <- err
}

func TestWatchExportExtendsDeadlineForSlowWriter(t *testing.T) {
	server, _, _ := importHandlerServer(t)
	server.importTransferTimeout = 30 * time.Second
	ended := time.Date(2026, 9, 25, 12, 1, 0, 0, time.UTC)
	server.playbackReader = &fakePlaybackReader{watches: []core.PlaybackWatch{exportHTTPWatch(ended)}}
	recorder := &deadlineRecorder{
		ResponseRecorder: httptest.NewRecorder(), writeDeadline: time.Now().Add(time.Millisecond),
		writeDelay: 10 * time.Millisecond,
	}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/exports/watches", "", core.PermissionAdminSettings)
	handler := loggingMiddleware(server.logger, telemetry.NopMetrics{})(http.HandlerFunc(server.handleExportWatches))
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Body.Len() == 0 || time.Until(recorder.writeDeadline) < time.Second {
		t.Fatalf("slow export = %d deadline %s bytes %d", recorder.Code, time.Until(recorder.writeDeadline), recorder.Body.Len())
	}
}

type exportZipEntries struct {
	names   []string
	data    map[string][]byte
	methods map[string]uint16
	flags   map[string]uint16
}

func readExportZip(t *testing.T, payload []byte) exportZipEntries {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("open export zip: %v", err)
	}
	entries := exportZipEntries{
		data: make(map[string][]byte), methods: make(map[string]uint16), flags: make(map[string]uint16),
	}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatalf("open %s: %v", file.Name, err)
		}
		data, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read %s: %v", file.Name, errors.Join(readErr, closeErr))
		}
		entries.names = append(entries.names, file.Name)
		entries.data[file.Name] = data
		entries.methods[file.Name] = file.Method
		entries.flags[file.Name] = file.Flags
	}
	return entries
}

func assertJSONContract(t *testing.T, document openAPIDocument, schema string, data []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode %s: %v", schema, err)
	}
	if err := validateOpenAPIValue(document, schema, value); err != nil {
		t.Fatalf("%s contract: %v; body %s", schema, err, data)
	}
}

func TestImportTransferOverrideLeavesGlobalDeadlinesConfigured(t *testing.T) {
	cfg := config.HTTPConfig{
		Addr: ":0", ReadHeaderTimeout: time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute,
	}
	server := newHTTPServer(cfg, http.NotFoundHandler())
	if server.ReadTimeout != 15*time.Second || server.WriteTimeout != 15*time.Second {
		t.Fatalf("global deadlines = read %s write %s", server.ReadTimeout, server.WriteTimeout)
	}
}

func importHandlerServer(t *testing.T) (*Server, *fakeImportManager, *recordingAudit) {
	t.Helper()
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	manager := &fakeImportManager{job: core.ImportJob{
		ID: "11111111-1111-4111-8111-111111111111", MediaServerID: importTestServerID,
		RequestedBy: testRequestAccountID, Source: core.ImportSourcePlaybackReporting,
		State: core.ImportPending, CreatedAt: now, UpdatedAt: now,
	}}
	audit := &recordingAudit{}
	server := &Server{
		logger: slog.New(slog.DiscardHandler), maxBodyBytes: 8192, imports: manager,
		audit: audit, auditFailureMetrics: telemetry.NopMetrics{}, importTransferTimeout: 10 * time.Minute,
	}
	return server, manager, audit
}

func bloomMultipart(t *testing.T, payload string) ([]byte, string) {
	t.Helper()
	return bloomMultipartWithExtra(t, payload, "")
}

func httpBloomArchive(t *testing.T) []byte {
	t.Helper()
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	entries := map[string]string{
		"manifest.json": `{"format_version":1,"bloom_version":"test","exported_at":"2026-09-25T12:00:00Z"}`,
		"watches.jsonl": `{}` + "\n",
		"summary.json":  `{"watch_records":1,"import_records":0,"watches_bytes":3,"imports_bytes":0}`,
	}
	for _, name := range []string{"manifest.json", "watches.jsonl", "summary.json"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := io.WriteString(entry, entries[name]); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close Bloom archive: %v", err)
	}
	return output.Bytes()
}

func bloomMultipartWithExtra(t *testing.T, payload, extraName string) ([]byte, string) {
	t.Helper()
	body, contentType := bloomMultipartWithType(t, payload, "application/x-ndjson", "watches.jsonl")
	if extraName == "" {
		return body, contentType
	}
	return bloomMultipartWithExtraAndType(t, payload, extraName, "application/x-ndjson", "watches.jsonl")
}

func bloomMultipartWithType(t *testing.T, payload, mediaType, filename string) ([]byte, string) {
	t.Helper()
	return bloomMultipartWithExtraAndType(t, payload, "", mediaType, filename)
}

func bloomMultipartWithExtraAndType(
	t *testing.T, payload, extraName, mediaType, filename string,
) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("media_server_id", importTestServerID); err != nil {
		t.Fatalf("write media_server_id: %v", err)
	}
	if err := writer.WriteField("source", "bloom_export"); err != nil {
		t.Fatalf("write source: %v", err)
	}
	header := make(textproto.MIMEHeader)
	header["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename)}
	header["Content-Type"] = []string{mediaType}
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("create file part: %v", err)
	}
	if _, err := io.Copy(part, strings.NewReader(payload)); err != nil {
		t.Fatalf("write file part: %v", err)
	}
	if extraName != "" {
		if err := writer.WriteField(extraName, "duplicate"); err != nil {
			t.Fatalf("write extra part: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func bloomMultipartForSource(t *testing.T, payload, source, filename string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("media_server_id", importTestServerID); err != nil {
		t.Fatalf("write media_server_id: %v", err)
	}
	if err := writer.WriteField("source", source); err != nil {
		t.Fatalf("write source: %v", err)
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create file part: %v", err)
	}
	if _, err := io.WriteString(part, payload); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func exportHTTPWatch(ended time.Time) core.PlaybackWatch {
	return core.PlaybackWatch{
		ID: "33333333-3333-4333-8333-333333333333", MediaServerID: importTestServerID,
		MediaServerName: "Jellyfin", MediaUserID: "user", Username: "Alice", DeviceID: "device",
		DeviceName: "TV", Client: "Web", ItemID: "item", ItemName: "Film", ItemType: "Movie",
		PlayMethod: core.PlayMethodDirectPlay, Source: core.WatchSourcePoll, State: core.WatchStopped,
		ActiveTime: time.Minute, StartedAt: ended.Add(-time.Minute), EndedAt: &ended,
	}
}
