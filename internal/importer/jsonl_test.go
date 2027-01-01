package importer

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestWatchJSONLRoundTripUsesOriginalWatchID(t *testing.T) {
	started := core.NormalizeTime(time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC))
	ended := started.Add(95 * time.Second)
	runtime := 42 * time.Minute
	season, episode, direct := int32(2), int32(7), true
	watch := core.PlaybackWatch{
		ID:            "11111111-1111-4111-8111-111111111111",
		MediaServerID: "22222222-2222-4222-8222-222222222222", MediaServerName: "Jellyfin",
		MediaUserID: "user-1", Username: "Alice", DeviceID: "device-1", DeviceName: "TV",
		Client: "Web", ItemID: "item-1", ItemName: "Episode", ItemType: "Episode",
		SeriesName: "Series", LibraryID: "library-1", LibraryName: "Shows",
		SeasonNumber: &season, EpisodeNumber: &episode, LastPosition: 45 * time.Second,
		PlayMethod: core.PlayMethodDirectPlay, State: core.WatchStopped,
		Stream: &core.StreamDetails{
			Container: "mkv", VideoCodec: "h264", AudioCodec: "aac", Bitrate: 1234,
			Width: 1920, Height: 1080, Framerate: 24, AudioChannels: 2,
			IsVideoDirect: &direct, IsAudioDirect: &direct, TranscodeReasons: []string{"ContainerBitrateExceedsLimit"},
		},
		Runtime: &runtime, Source: core.WatchSourceImport, ImportSource: core.ImportSourceStatisticsBackup,
		ImportRecordID: "activity-77", ImportOriginRecordID: "77",
		ActiveTime: 90 * time.Second, StartedAt: started, EndedAt: &ended,
	}
	var output bytes.Buffer
	if err := EncodeWatchJSONL(&output, watch); err != nil {
		t.Fatalf("EncodeWatchJSONL: %v", err)
	}
	record, err := DecodeWatchJSONL(output.Bytes())
	if err != nil {
		t.Fatalf("decodeJSONLRecord: %v", err)
	}
	if record.RecordID != watch.ID || record.Duration != watch.ActiveTime || record.Username != watch.Username ||
		record.DeviceID != watch.DeviceID || record.SeriesName != watch.SeriesName ||
		record.LibraryID != watch.LibraryID || record.LibraryName != watch.LibraryName ||
		record.SeasonNumber == nil || *record.SeasonNumber != season ||
		record.EpisodeNumber == nil || *record.EpisodeNumber != episode ||
		record.LastPosition != watch.LastPosition || !reflect.DeepEqual(record.Stream, watch.Stream) ||
		record.Runtime == nil || *record.Runtime != runtime ||
		record.EndedAt == nil || !record.EndedAt.Equal(ended) || record.OriginRecordID != "77" {
		t.Fatalf("round trip = %+v", record)
	}
	var wire bloomExportRecord
	if err := json.Unmarshal(output.Bytes(), &wire); err != nil || wire.RuntimeMS == nil || *wire.RuntimeMS != 2520000 {
		t.Fatalf("exported runtime = %v, %v", wire.RuntimeMS, err)
	}
}

func TestWatchJSONLRejectsSchemaDriftAndControlCharacters(t *testing.T) {
	base := validJSONLFixture()
	for _, line := range []string{
		strings.Replace(base, `"item_name":"Film"`, `"item_name":"bad\nname"`, 1),
		strings.TrimSuffix(base, "}") + `,"extra":true}`,
		base + ` {}`,
		strings.Replace(base, `"ended_at":"2026-09-25T12:01:00Z"`, `"ended_at":null`, 1),
		strings.Replace(base, `"position_ms":0`, `"position_ms":9223372036854775807`, 1),
		strings.Replace(base, `"runtime_ms":null`, `"runtime_ms":9223372036855`, 1),
		strings.TrimSuffix(base, "}") + `,"import_origin_record_id":"` +
			strings.Repeat("x", core.MaxImportOriginRecordIDBytes+1) + `"}`,
	} {
		if _, err := DecodeWatchJSONL([]byte(line)); err == nil {
			t.Errorf("DecodeWatchJSONL accepted %s", line)
		}
	}
}

// Earlier versions stored the text of a media server on SQLite without a check, and
// wrote it into their exports.
func TestWatchJSONLRepairsZeroBytesOfEarlierVersions(t *testing.T) {
	line := strings.NewReplacer(`"item_name":"Film"`, `"item_name":"Fi\u0000lm"`, `"device_id":"`, `"device_id":"\u0000`).Replace(validJSONLFixture())
	record, err := DecodeWatchJSONL([]byte(line))
	if err != nil || record.ItemName != "Film" || record.DeviceID != "" {
		t.Fatalf("record = %+v, %v, want the repaired name and no device", record, err)
	}
	if _, err := DecodeWatchJSONL([]byte(strings.Replace(line, `"item_id":"`, `"item_id":"\u0000`, 1))); err == nil {
		t.Error("an item identifier with a zero byte was accepted")
	}
}

func TestWatchJSONLLeavesOutAnInvalidDeviceID(t *testing.T) {
	for _, id := range []string{`a\tb`, `a\u0096b`, strings.Repeat("x", core.MaxPlaybackDeviceIDBytes+1)} {
		line := strings.Replace(validJSONLFixture(), `"device_id":""`, `"device_id":"`+id+`"`, 1)
		if record, err := DecodeWatchJSONL([]byte(line)); err != nil || record.RecordID == "" || record.DeviceID != "" {
			t.Errorf("%.20q: device %q, %v, want the watch without a device ID", id, record.DeviceID, err)
		}
	}
}

// A played mark gets its library from the catalog, which has no name for it.
func TestWatchJSONLLibraryWithoutName(t *testing.T) {
	const pair = `"library_id":"","library_name":""`
	base := validJSONLFixture()
	if !strings.Contains(base, pair) {
		t.Fatal("the fixture has no empty library")
	}
	record, err := DecodeWatchJSONL([]byte(strings.Replace(base, pair, `"library_id":"library-1","library_name":""`, 1)))
	if err != nil || record.LibraryID != "library-1" {
		t.Fatalf("record = %+v, %v", record, err)
	}
	if _, err := DecodeWatchJSONL([]byte(strings.Replace(base, pair, `"library_id":"","library_name":"Films"`, 1))); err == nil {
		t.Error("a library name without an identifier was accepted")
	}
}

func TestReadJSONLLinesCountsBlankLinesWithoutEndingBatch(t *testing.T) {
	input := validJSONLFixture() + "\n\n" + validJSONLFixture() + "\n"
	reader := bufio.NewReaderSize(strings.NewReader(input), maxJSONLLineBytes+1)
	records, offset, skipped, _, err := readJSONLLines(context.Background(), reader, 0)
	if err != nil || len(records) != 2 || skipped != 1 || offset != int64(len(input)) {
		t.Fatalf("readJSONLLines = %d records, offset %d, skipped %d, %v", len(records), offset, skipped, err)
	}
}

func TestBloomUploadImportsValidThreeEntryExport(t *testing.T) {
	staging := newJSONLTestStaging(t)
	payload := zipFixture(t, map[string]string{
		"manifest.json": validManifestFixture(),
		"watches.jsonl": validJSONLFixture() + "\n",
		"summary.json":  validSummaryFixture(1),
	})
	id, err := staging.stage(t.Context(), bytes.NewReader(payload), staticClock{time.Now()})
	if err != nil {
		t.Fatalf("stage zip: %v", err)
	}
	cursor, err := encodeFileCursor(fileCursor{ID: id})
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	records, _, _, err := (&jsonlReader{staging: staging}).ReadImportBatch(t.Context(), core.ImportJob{Cursor: cursor})
	if err != nil || len(records) != 1 || records[0].RecordID == "" {
		t.Fatalf("ReadImportBatch = %+v, %v", records, err)
	}
}

func TestBloomUploadRejectsBareJSONL(t *testing.T) {
	if err := openStagedWatch(t, []byte(validJSONLFixture()+"\n")); err == nil {
		t.Fatal("openWatchUpload accepted bare JSONL")
	}
}

func TestBloomUploadRejectsUnderdeclaredCentralDirectory(t *testing.T) {
	if err := openStagedWatch(t, underdeclaredCentralDirectoryFixture()); err == nil {
		t.Fatal("openWatchUpload accepted an underdeclared central directory")
	}
}

func TestBloomUploadRejectsUnsafeZipShapes(t *testing.T) {
	tests := map[string][]byte{
		"missing watches": zipFixture(t, map[string]string{"manifest.json": validManifestFixture()}),
		"missing manifest": zipFixture(t, map[string]string{
			"watches.jsonl": validJSONLFixture() + "\n", "summary.json": validSummaryFixture(1),
		}),
		"missing summary": zipFixture(t, map[string]string{
			"manifest.json": validManifestFixture(), "watches.jsonl": validJSONLFixture() + "\n",
		}),
		"nested archive": zipFixture(t, map[string]string{
			"watches.jsonl": validJSONLFixture() + "\n",
			"nested.bin":    string(zipFixture(t, map[string]string{"inside": "data"})),
		}),
		"empty nested archive": zipFixture(t, map[string]string{
			"watches.jsonl": validJSONLFixture() + "\n",
			"nested.bin":    string(zipFixture(t, map[string]string{})),
		}),
		"too many entries": tooManyZipEntries(t),
		"stored entry":     bloomArchiveWithMethod(t, zip.Store),
		"excessive ratio":  excessiveRatioArchive(t),
		"oversized entry":  oversizedZipEntry(t),
	}
	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			staging := newJSONLTestStaging(t)
			id, err := staging.stage(t.Context(), bytes.NewReader(payload), staticClock{time.Now()})
			if err != nil {
				t.Fatalf("stage zip: %v", err)
			}
			cursor, err := encodeFileCursor(fileCursor{ID: id})
			if err != nil {
				t.Fatalf("encode cursor: %v", err)
			}
			if _, _, _, err := (&jsonlReader{staging: staging}).ReadImportBatch(
				t.Context(), core.ImportJob{Cursor: cursor},
			); err == nil {
				t.Fatal("ReadImportBatch accepted unsafe zip")
			}
		})
	}
}

func TestBloomUploadRejectsInvalidManifestAndSummary(t *testing.T) {
	validManifest := validManifestFixture()
	validSummary := validSummaryFixture(1)
	tests := map[string]map[string]string{
		"arbitrary text manifest": bloomArchiveEntries("not JSON", validSummary),
		"unknown manifest field": bloomArchiveEntries(
			strings.TrimSuffix(validManifest, "}")+`,"unknown":true}`, validSummary,
		),
		"wrong manifest version": bloomArchiveEntries(
			strings.Replace(validManifest, `"format_version":1`, `"format_version":2`, 1), validSummary,
		),
		"missing manifest field": bloomArchiveEntries(
			`{"format_version":1,"bloom_version":"test"}`, validSummary,
		),
		"summary with only watch records": bloomArchiveEntries(validManifest, `{"watch_records":1}`),
		"negative summary counter": bloomArchiveEntries(
			validManifest, `{"watch_records":1,"import_records":-1,"watches_bytes":1,"imports_bytes":0}`,
		),
	}
	for name, entries := range tests {
		t.Run(name, func(t *testing.T) {
			if err := openStagedWatch(t, zipFixture(t, entries)); err == nil {
				t.Fatal("openWatchUpload accepted invalid export metadata")
			}
		})
	}
}

func bloomArchiveEntries(manifest, summary string) map[string]string {
	return map[string]string{
		"manifest.json": manifest,
		"watches.jsonl": validJSONLFixture() + "\n",
		"summary.json":  summary,
	}
}

func TestBloomUploadBoundsCentralDirectoryBeforeZipReader(t *testing.T) {
	fixture := zipFixture(t, map[string]string{
		"manifest.json": validManifestFixture(), "watches.jsonl": validJSONLFixture() + "\n",
		"summary.json": validSummaryFixture(1),
	})
	tests := []struct {
		name          string
		records       uint16
		directorySize uint32
	}{
		{name: "huge declared entry count", records: 60_000},
		{name: "oversized declared directory", directorySize: maxImportCentralDirectoryBytes + 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload := bytes.Clone(fixture)
			end := bytes.LastIndex(payload, []byte{'P', 'K', 0x05, 0x06})
			if end < 0 {
				t.Fatal("fixture does not contain an end-of-central-directory record")
			}
			if test.records != 0 {
				binary.LittleEndian.PutUint16(payload[end+8:end+10], test.records)
				binary.LittleEndian.PutUint16(payload[end+10:end+12], test.records)
			}
			if test.directorySize != 0 {
				binary.LittleEndian.PutUint32(payload[end+12:end+16], test.directorySize)
			}
			if err := openStagedWatch(t, payload); !errors.Is(err, errImportArchiveDirectoryBounds) {
				t.Fatalf("openWatchUpload = %v, want directory bound", err)
			}
		})
	}
}

func openStagedWatch(t *testing.T, payload []byte) error {
	t.Helper()
	staging := newJSONLTestStaging(t)
	id, err := staging.stage(t.Context(), bytes.NewReader(payload), staticClock{time.Now()})
	if err != nil {
		t.Fatalf("stage zip: %v", err)
	}
	upload, err := staging.open(t.Context(), id)
	if err != nil {
		t.Fatalf("open staged zip: %v", err)
	}
	_, err = openWatchUpload(t.Context(), upload, 0)
	return err
}

func TestDiscardUploadPrefixStopsAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	reader := &cancelAfterFirstRead{cancel: cancel}
	_, err := discardUploadPrefix(ctx, reader, 2*discardUploadBlockBytes)
	if !errors.Is(err, context.Canceled) || errors.Is(err, core.ErrInvalidArgument) || reader.reads != 1 {
		t.Fatalf("discardUploadPrefix = reads %d, error %v", reader.reads, err)
	}
}

type cancelAfterFirstRead struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancelAfterFirstRead) Read(destination []byte) (int, error) {
	r.reads++
	clear(destination)
	if r.reads == 1 {
		r.cancel()
	}
	return len(destination), nil
}

func TestBloomUploadRejectsMalformedAndOversizedZip64Records(t *testing.T) {
	tests := map[string][]byte{
		"missing locator":          zip64EndFixture(t, false, 44),
		"oversized record":         zip64EndFixture(t, true, maxImportCentralDirectoryBytes+1),
		"bogus directory interval": bogusZip64DirectoryFixture(t),
	}
	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			if err := validateZipDirectory(payloadReaderAt(payload), int64(len(payload))); err == nil {
				t.Fatal("validateZipDirectory accepted invalid ZIP64 metadata")
			}
		})
	}
}

func underdeclaredCentralDirectoryFixture() []byte {
	const (
		localHeaderBytes = 30
		headerCount      = math.MaxUint16 + 2
	)
	payload := make([]byte, localHeaderBytes+headerCount*zipDirectoryHeaderBytes+zipEndRecordBytes)
	binary.LittleEndian.PutUint32(payload[0:4], 0x04034b50)
	for index := range headerCount {
		offset := localHeaderBytes + index*zipDirectoryHeaderBytes
		binary.LittleEndian.PutUint32(payload[offset:offset+4], zipDirectoryHeaderSignature)
	}
	end := len(payload) - zipEndRecordBytes
	binary.LittleEndian.PutUint32(payload[end:end+4], zipEndSignature)
	binary.LittleEndian.PutUint16(payload[end+8:end+10], 1)
	binary.LittleEndian.PutUint16(payload[end+10:end+12], 1)
	binary.LittleEndian.PutUint32(payload[end+12:end+16], zipDirectoryHeaderBytes)
	binary.LittleEndian.PutUint32(payload[end+16:end+20], localHeaderBytes)
	return payload
}

func bogusZip64DirectoryFixture(t *testing.T) []byte {
	t.Helper()
	payload := zipFixture(t, map[string]string{
		"manifest.json": validManifestFixture(), "watches.jsonl": validJSONLFixture() + "\n",
		"summary.json": validSummaryFixture(1),
	})
	end := bytes.LastIndex(payload, []byte{'P', 'K', 0x05, 0x06})
	if end < 0 {
		t.Fatal("fixture does not contain an end-of-central-directory record")
	}
	directorySize := binary.LittleEndian.Uint32(payload[end+12 : end+16])
	directoryOffset := binary.LittleEndian.Uint32(payload[end+16 : end+20])
	record := make([]byte, zip64EndRecordBytes)
	binary.LittleEndian.PutUint32(record[0:4], zip64EndSignature)
	binary.LittleEndian.PutUint64(record[4:12], zip64EndRecordBytes-12)
	binary.LittleEndian.PutUint64(record[24:32], 3)
	binary.LittleEndian.PutUint64(record[32:40], 3)
	binary.LittleEndian.PutUint64(record[40:48], uint64(directorySize-1))
	binary.LittleEndian.PutUint64(record[48:56], uint64(directoryOffset))
	locator := make([]byte, zip64LocatorBytes)
	binary.LittleEndian.PutUint32(locator[0:4], zip64LocatorSignature)
	binary.LittleEndian.PutUint64(locator[8:16], uint64(end))
	binary.LittleEndian.PutUint32(locator[16:20], 1)
	result := append(bytes.Clone(payload[:end]), record...)
	result = append(result, locator...)
	legacyEnd := bytes.Clone(payload[end:])
	binary.LittleEndian.PutUint16(legacyEnd[8:10], math.MaxUint16)
	binary.LittleEndian.PutUint16(legacyEnd[10:12], math.MaxUint16)
	binary.LittleEndian.PutUint32(legacyEnd[12:16], math.MaxUint32)
	binary.LittleEndian.PutUint32(legacyEnd[16:20], math.MaxUint32)
	return append(result, legacyEnd...)
}

type payloadReaderAt []byte

func (p payloadReaderAt) ReadAt(buffer []byte, offset int64) (int, error) {
	return bytes.NewReader(p).ReadAt(buffer, offset)
}

func zip64EndFixture(t *testing.T, locator bool, recordSize uint64) []byte {
	t.Helper()
	payload := make([]byte, zip64EndRecordBytes)
	binary.LittleEndian.PutUint32(payload[0:4], zip64EndSignature)
	binary.LittleEndian.PutUint64(payload[4:12], recordSize)
	if locator {
		locatorRecord := make([]byte, zip64LocatorBytes)
		binary.LittleEndian.PutUint32(locatorRecord[0:4], zip64LocatorSignature)
		binary.LittleEndian.PutUint32(locatorRecord[16:20], 1)
		payload = append(payload, locatorRecord...)
	}
	end := make([]byte, zipEndRecordBytes)
	binary.LittleEndian.PutUint32(end[0:4], zipEndSignature)
	binary.LittleEndian.PutUint16(end[8:10], math.MaxUint16)
	binary.LittleEndian.PutUint16(end[10:12], math.MaxUint16)
	binary.LittleEndian.PutUint32(end[12:16], math.MaxUint32)
	binary.LittleEndian.PutUint32(end[16:20], math.MaxUint32)
	return append(payload, end...)
}

func tooManyZipEntries(t *testing.T) []byte {
	t.Helper()
	entries := make(map[string]string, maxImportArchiveEntries+1)
	entries["watches.jsonl"] = validJSONLFixture() + "\n"
	for index := range maxImportArchiveEntries {
		entries[fmt.Sprintf("entry-%d", index)] = "value"
	}
	return zipFixture(t, entries)
}

func oversizedZipEntry(t *testing.T) []byte {
	t.Helper()
	return rawZipEntry(t, "watches.jsonl", core.MaxImportArchiveEntryBytes+1, 1)
}

func excessiveRatioArchive(t *testing.T) []byte {
	t.Helper()
	return rawZipEntry(t, "watches.jsonl", core.MaxImportDecompressionRatio+1, 1)
}

func rawZipEntry(t *testing.T, name string, uncompressed, compressed uint64) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.UncompressedSize64 = uncompressed
	header.CompressedSize64 = compressed
	entry, err := writer.CreateRaw(header)
	if err != nil {
		t.Fatalf("create raw entry: %v", err)
	}
	if _, err := entry.Write(make([]byte, int(compressed))); err != nil {
		t.Fatalf("write raw entry: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close raw archive: %v", err)
	}
	return output.Bytes()
}

func newJSONLTestStaging(t *testing.T) *Staging {
	t.Helper()
	staging, err := NewStaging(newMemoryUploadStore(), 10*time.Minute)
	if err != nil {
		t.Fatalf("NewStaging: %v", err)
	}
	return staging
}

func zipFixture(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for name, value := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip entry: %v", err)
		}
		if _, err := entry.Write([]byte(value)); err != nil {
			t.Fatalf("write zip entry: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return output.Bytes()
}

// AC-6 of specs/0001.
func TestWatchJSONLReadsTheEarlierImportSourceName(t *testing.T) {
	line := strings.Replace(validJSONLFixture(), `"source":"poll"`,
		`"source":"import","import_source":"jellystat","import_record_id":"activity-1"`, 1)
	record, err := DecodeWatchJSONL([]byte(line))
	if err != nil || record.RecordID != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("export of an earlier version = %+v, %v", record, err)
	}
	unknown := strings.Replace(line, `"jellystat"`, `"another_tool"`, 1)
	if _, err := DecodeWatchJSONL([]byte(unknown)); err == nil {
		t.Fatal("an unknown import source was accepted")
	}
}

func validJSONLFixture() string {
	return `{"id":"11111111-1111-4111-8111-111111111111",` +
		`"media_server_id":"22222222-2222-4222-8222-222222222222","media_server_name":"Jellyfin",` +
		`"media_user_id":"user","username":"Alice","device_id":"","device_name":"TV",` +
		`"client":"Web","item_id":"item","item_name":"Film","item_type":"Movie","series_name":"",` +
		`"library_id":"","library_name":"","season_number":null,"episode_number":null,` +
		`"position_ms":0,"runtime_ms":null,"paused":false,"play_method":"direct_play","source":"poll",` +
		`"active_seconds":60,"started_at":"2026-09-25T12:00:00Z","ended_at":"2026-09-25T12:01:00Z"}`
}

func validManifestFixture() string {
	return `{"format_version":1,"bloom_version":"test","exported_at":"2026-09-25T12:00:00Z"}`
}

func validSummaryFixture(records int) string {
	return fmt.Sprintf(
		`{"watch_records":%d,"import_records":0,"watches_bytes":1,"imports_bytes":0}`,
		records,
	)
}
