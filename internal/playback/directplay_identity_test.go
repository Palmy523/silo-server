package playback

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A direct stream's end log names the session and file it served, so the
// bytes a play received can be matched to its history row.
func TestDirectStreamEndLogNamesSession(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	r := httptest.NewRequest(http.MethodGet, "/stream", nil)
	r = r.WithContext(WithDirectStreamIdentity(r.Context(), "session-1", 42))
	media := &MediaContent{Name: "movie.mp4", Size: 4, ModTime: time.Unix(0, 0), ReadSeeker: strings.NewReader("data")}
	if err := ServeDirectPlayContent(httptest.NewRecorder(), r, media); err != nil {
		t.Fatalf("serve: %v", err)
	}
	line := logs.String()
	if !strings.Contains(line, "direct stream ended") || !strings.Contains(line, "playback_session_id=session-1") || !strings.Contains(line, "media_file_id=42") {
		t.Fatalf("log = %q, want the session and file", line)
	}
}
