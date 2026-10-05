package playback

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func writeBox(t *testing.T, buf []byte, off int, size int, typ string) {
	t.Helper()
	binary.BigEndian.PutUint32(buf[off:], uint32(size))
	copy(buf[off+4:], typ)
}

func TestMp4PlayablePrefixEnd(t *testing.T) {
	const moovSize = 3 << 20
	total := 8 + moovSize + 8
	buf := make([]byte, total)
	writeBox(t, buf, 0, 8, "ftyp")
	writeBox(t, buf, 8, moovSize, "moov")
	writeBox(t, buf, 8+moovSize, 8, "mdat")

	dir := t.TempDir()
	path := filepath.Join(dir, "faststart.mp4")
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })

	if got := mp4PlayablePrefixEnd(f, int64(len(buf))); got != int64(8+moovSize) {
		t.Fatalf("prefix end = %d, want %d", got, 8+moovSize)
	}
	if got := synthesizedDirectPlayEnd(f, int64(len(buf))); got != int64(8+moovSize) {
		t.Fatalf("synthesized end = %d, want %d", got, 8+moovSize)
	}
}

func TestServeDirectPlaySynthesizesMp4MoovPrefix(t *testing.T) {
	const moovSize = 3 << 20
	total := 8 + moovSize + 8
	buf := make([]byte, total)
	writeBox(t, buf, 0, 8, "ftyp")
	writeBox(t, buf, 8, moovSize, "moov")
	writeBox(t, buf, 8+moovSize, 8, "mdat")

	path := filepath.Join(t.TempDir(), "large.mp4")
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rr := httptest.NewRecorder()
	if err := ServeDirectPlay(rr, req, path); err != nil {
		t.Fatalf("ServeDirectPlay: %v", err)
	}
	if rr.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", rr.Code)
	}
	wantLen := 8 + moovSize
	if rr.Body.Len() != wantLen {
		t.Fatalf("body len = %d, want %d", rr.Body.Len(), wantLen)
	}
}
