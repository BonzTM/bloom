package http

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// maxActivityExportRows bounds one download; a spreadsheet opens little more.
const maxActivityExportRows = 100_000

var activityExportColumns = []string{
	"started_at", "ended_at", "person", "person_id", "title", "series", "season", "episode", "type",
	"library", "server", "client", "device", "delivery", "transcode_reasons", "watched_seconds",
	"width", "height", "video_codec", "audio_codec", "bitrate", "source", "import_source", "watch_id",
}

// handleExportActivity streams the filtered activity as CSV, newest first. It
// shows nothing its caller could not page through, so it needs no more than the
// permission to read activity.
func (s *Server) handleExportActivity(w http.ResponseWriter, r *http.Request) {
	query, fields := activityExportQuery(r)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	if err := s.setExportWriteDeadline(w); err != nil {
		s.failActivityExport(w, r, fmt.Errorf("extend activity export deadline: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.importTransferTimeout)
	defer cancel()
	// The first page is read before the response starts, so a store that is down
	// still answers with an error.
	first, err := s.activityReader.ListActivity(ctx, query)
	if err != nil {
		s.failActivityExport(w, r, err)
		return
	}
	if !s.commitActivityExport(w, r) {
		return
	}
	if err := s.streamActivityCSV(ctx, w, query, first, maxActivityExportRows); err != nil {
		s.emitImportAudit(r, "activity.export", "activity", telemetry.AuditFailure, "failed")
		s.logger.ErrorContext(r.Context(), "stream activity export", "error", err)
		panic(http.ErrAbortHandler)
	}
	s.emitImportAudit(r, "activity.export", "activity", telemetry.AuditSuccess, "exported")
}

func activityExportQuery(r *http.Request) (core.ActivityQuery, []httputil.FieldError) {
	query, _, fields := parseActivityQuery(r)
	values := r.URL.Query()
	for _, name := range []string{"cursor", "limit"} {
		if values.Has(name) {
			fields = append(fields, activityField(name, "is not supported for exports"))
		}
	}
	query.Limit = core.MaxActivityExportPageSize
	return query, fields
}

func (s *Server) failActivityExport(w http.ResponseWriter, r *http.Request, err error) {
	s.emitImportAudit(r, "activity.export", "activity", telemetry.AuditFailure, "failed")
	writeError(w, r, s.logger, err)
}

func (s *Server) commitActivityExport(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(
		`attachment; filename="bloom-activity-%s.csv"`, s.clock.Now().UTC().Format(time.DateOnly)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if streamingSessionCommitFailed(w) {
		s.emitImportAudit(r, "activity.export", "activity", telemetry.AuditFailure, "failed")
		return false
	}
	return true
}

// streamActivityCSV writes page after page and holds only one of them. A
// download that reaches the row limit says so in its last row.
func (s *Server) streamActivityCSV(
	ctx context.Context, w io.Writer, query core.ActivityQuery, page []core.PlaybackWatch, maxRows int,
) error {
	out := bufio.NewWriter(w)
	// Spreadsheets read UTF-8 correctly only when the file starts with this mark.
	if _, err := out.WriteString("\uFEFF"); err != nil {
		return err
	}
	if err := writeCSVRow(out, activityExportColumns); err != nil {
		return err
	}
	for rows := 0; len(page) > 0; {
		for _, watch := range page {
			if rows == maxRows {
				note := fmt.Sprintf("Stopped after %d rows. Narrow the filter to export the rest.", maxRows)
				return finishCSV(out, writeCSVRow(out, []string{note}))
			}
			if err := writeCSVRow(out, activityCSVRow(watch)); err != nil {
				return err
			}
			rows++
		}
		if len(page) < query.Limit {
			break
		}
		last := page[len(page)-1]
		query.Before = &core.ActivityCursor{StartedAt: last.StartedAt, ID: last.ID}
		var err error
		if page, err = s.activityReader.ListActivity(ctx, query); err != nil {
			return fmt.Errorf("read activity page: %w", err)
		}
	}
	return finishCSV(out, nil)
}

func finishCSV(out *bufio.Writer, err error) error {
	if err != nil {
		return err
	}
	return out.Flush()
}

func activityCSVRow(watch core.PlaybackWatch) []string {
	stream := watch.Stream
	if stream == nil {
		stream = &core.StreamDetails{}
	}
	ended := ""
	if watch.EndedAt != nil {
		ended = watch.EndedAt.UTC().Format(time.RFC3339)
	}
	return []string{
		watch.StartedAt.UTC().Format(time.RFC3339), ended, watch.Username, watch.MediaUserID,
		watch.ItemName, watch.SeriesName, optionalNumber(watch.SeasonNumber), optionalNumber(watch.EpisodeNumber),
		watch.ItemType, watch.LibraryName, watch.MediaServerName, watch.Client, watch.DeviceName,
		string(watch.PlayMethod), strings.Join(stream.TranscodeReasons, " | "),
		strconv.FormatInt(int64(watch.ActiveTime/time.Second), 10),
		knownNumber(int64(stream.Width)), knownNumber(int64(stream.Height)), stream.VideoCodec, stream.AudioCodec,
		knownNumber(stream.Bitrate), string(watch.Source), string(watch.ImportSource), watch.ID,
	}
}

func optionalNumber(value *int32) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(int64(*value), 10)
}

func knownNumber(value int64) string {
	if value == 0 {
		return ""
	}
	return strconv.FormatInt(value, 10)
}

// formulaStart finds a character that makes a spreadsheet run a cell, at the
// start of the cell or after the semicolon some locales split cells on.
var formulaStart = regexp.MustCompile("(^|;)([ \\x{00A0}]*[=+\\-@\uFF1D\uFF0B\uFF0D\uFF20])")

// flatSpace turns tabs and line breaks into spaces: they can start a formula or
// a new cell, and no value here needs them.
var flatSpace = strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")

// csvCell quotes one value. Titles, names, and devices come from media servers
// and their users, so a value that could start a formula is marked as text with
// an apostrophe.
// See https://owasp.org/www-community/attacks/CSV_Injection.
func csvCell(value string) string {
	safe := formulaStart.ReplaceAllString(flatSpace.Replace(value), "$1'$2")
	return `"` + strings.ReplaceAll(safe, `"`, `""`) + `"`
}

func writeCSVRow(out *bufio.Writer, values []string) error {
	for index, value := range values {
		if index > 0 {
			if err := out.WriteByte(','); err != nil {
				return err
			}
		}
		if _, err := out.WriteString(csvCell(value)); err != nil {
			return err
		}
	}
	_, err := out.WriteString("\r\n")
	return err
}
