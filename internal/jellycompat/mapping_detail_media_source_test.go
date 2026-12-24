package jellycompat

import (
	"strings"
	"testing"

	"github.com/Silo-Server/silo-server/internal/catalog"
)

func TestDetailMediaSourceDTO_DirectPlayStreamURL(t *testing.T) {
	version := catalog.FileVersion{
		FileID:   14029,
		FilePath: "/archive/movie.mp4",
		Container: "mp4",
		Duration: 6000,
		Bitrate:  4000,
	}
	routeItemID := "02c00106-b9b7-1f00-0000-000000000000"
	sourceID := "03000000-0000-0000-0000-0000000036cd"
	dto := detailMediaSourceDTO(routeItemID, sourceID, version, nil)

	if dto.TranscodingSubProtocol != "http" {
		t.Fatalf("TranscodingSubProtocol = %q, want http", dto.TranscodingSubProtocol)
	}
	if !dto.IsRemote {
		t.Fatal("IsRemote = false, want true for HTTP direct play")
	}
	if dto.SupportsTranscoding {
		t.Fatal("SupportsTranscoding = true on item detail without TranscodingUrl")
	}
	if dto.DirectStreamURL == "" {
		t.Fatal("DirectStreamURL missing on item detail")
	}
	if !strings.Contains(dto.DirectStreamURL, "static=true") {
		t.Fatalf("DirectStreamURL = %q, want static direct play", dto.DirectStreamURL)
	}
	if strings.Contains(dto.DirectStreamURL, "hls") {
		t.Fatalf("DirectStreamURL must not reference HLS: %q", dto.DirectStreamURL)
	}
}