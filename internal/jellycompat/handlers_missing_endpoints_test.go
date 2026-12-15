package jellycompat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCanonicalizeCompatPathRokuRoutes(t *testing.T) {
	cases := map[string]string{
		"/items/":                          "/Items",
		"/ITEMS/":                          "/Items",
		"/items/filters2":                  "/Items/Filters2",
		"/videos/abc/audio-v2/master.m3u8": "/Videos/abc/audio-v2/master.m3u8",
		"/WEB/":                            "/web/",
		"/videos/abc/additionalparts":      "/Videos/abc/AdditionalParts",
		"/Items/abc/Collections":           "/Items/abc/Collections",
		"/web/":                            "/web/",
	}
	for path, want := range cases {
		if got := canonicalizeCompatPath(path); got != want {
			t.Errorf("canonicalizeCompatPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestRokuDetailStubsReturnEmptyArray(t *testing.T) {
	items := &ItemsHandler{}
	images := &ImagesHandler{}
	sessionCtx := context.WithValue(context.Background(), compatSessionKey, &Session{})

	cases := []struct {
		name string
		h    http.HandlerFunc
		path string
	}{
		{"additional parts", items.HandleAdditionalParts, "/Videos/abc/AdditionalParts"},
		{"image list", images.HandleItemImageList, "/Items/abc/Images"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req = req.WithContext(sessionCtx)
			rec := httptest.NewRecorder()
			tc.h(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
				t.Fatalf("body = %q, want []", got)
			}
		})
	}
}
