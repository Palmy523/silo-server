package playback

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Silo-Server/silo-server/internal/httpstream"
)

// Direct play byte source (telemetry only; does not affect routing).
const (
	PlayOriginLocal = "local"
	PlayOriginGCS   = "gcs"
)

// MediaContent is a readable media object for direct play (local file or cloud range reader).
type MediaContent struct {
	Name       string
	Size       int64
	ModTime    time.Time
	ETag       string
	PlayOrigin string // PlayOriginLocal or PlayOriginGCS when set by the opener
	io.ReadSeeker
	io.ReaderAt
	io.Closer
}

// ServeDirectPlayContent serves byte ranges from a MediaContent source.
func ServeDirectPlayContent(w http.ResponseWriter, r *http.Request, media *MediaContent) error {
	if media == nil || media.ReadSeeker == nil {
		http.Error(w, "file not found", http.StatusNotFound)
		return io.EOF
	}
	streamWriter := httpstream.NewRollingDeadlineWriter(w)
	w = streamWriter
	w = &directPlayResponseWriter{
		RollingDeadlineWriter: streamWriter,
		size:                  media.Size,
	}

	w.Header().Del("ETag")
	etag := media.ETag
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.Header().Set("Content-Type", MimeFromExtension(media.Name))

	hadRange := len(r.Header.Values("Range")) > 0
	hadIfMatch := len(r.Header.Values("If-Match")) > 0
	hadIfRange := len(r.Header.Values("If-Range")) > 0
	ifRangeResult := directStreamIfRangeResult(r, etag, media.ModTime)
	directStreamActive.Inc()
	http.ServeContent(w, r, media.Name, media.ModTime, media.ReadSeeker)
	outcome := streamWriter.Outcome(r.Context())
	status := streamWriter.StatusCode()
	bytesSent := streamWriter.BytesWritten()
	rangeStart := directStreamRangeStart(status, w.Header().Get("Content-Range"))
	recordDirectStreamEnd(outcome, status, bytesSent, rangeStart)
	logAttrs := []any{
		"component", "playback",
		"outcome", outcome,
		"status", status,
		"bytes_sent", bytesSent,
		"range_requested", hadRange,
		"range_start", rangeStart,
		"had_if_match", hadIfMatch,
		"had_if_range", hadIfRange,
		"conditional_result", directStreamConditionalResult(status, hadIfMatch, hadIfRange, ifRangeResult),
	}
	if origin := stringsTrim(media.PlayOrigin); origin != "" {
		logAttrs = append(logAttrs, "play_origin", origin)
	}
	logAttrs = append(logAttrs, directStreamIdentityAttrs(r.Context())...)
	slog.InfoContext(r.Context(), "direct stream ended", logAttrs...)
	return nil
}

func stringsTrim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	return s
}
