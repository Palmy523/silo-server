package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/Silo-Server/silo-server/internal/catalog"
	"github.com/Silo-Server/silo-server/internal/models"
)

type fakeEpisodeLookup struct {
	episode *models.Episode
	err     error
}

func (f fakeEpisodeLookup) GetByID(context.Context, string) (*models.Episode, error) {
	return f.episode, f.err
}

type fakeSeriesLookup struct {
	item *models.MediaItem
	err  error
}

func (f fakeSeriesLookup) GetByID(context.Context, string) (*models.MediaItem, error) {
	return f.item, f.err
}

func serveEpisodeFlag(t *testing.T, episodes episodeBadTitleLookup, series seriesBadTitleLookup, body string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	router.Post("/pipeline/episodes/{contentId}/bad-title", func(w http.ResponseWriter, r *http.Request) {
		HandleFlagPipelineEpisodeBadTitle(w, r, episodes, series)
	})
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, "/pipeline/episodes/ep-1/bad-title", reader)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestFlagEpisodeBadTitleRequiresCatalog(t *testing.T) {
	rec := serveEpisodeFlag(t, nil, nil, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestFlagEpisodeBadTitleMissingEpisode(t *testing.T) {
	rec := serveEpisodeFlag(t, fakeEpisodeLookup{err: catalog.ErrEpisodeNotFound}, fakeSeriesLookup{}, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestFlagEpisodeBadTitlePostsTheSeriesEpisode(t *testing.T) {
	var gotPath string
	var got map[string]any
	pipeline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer pipeline.Close()
	t.Setenv("SILO_PIPELINE_URL", pipeline.URL)
	t.Setenv("SILO_PIPELINE_TOKEN", "secret")

	rec := serveEpisodeFlag(t,
		fakeEpisodeLookup{episode: &models.Episode{
			ContentID: "ep-1", SeriesID: "show-1", SeasonNumber: 0, EpisodeNumber: 3, Title: "Special",
		}},
		fakeSeriesLookup{item: &models.MediaItem{ContentID: "show-1", Title: "Show", Year: 2019, TmdbID: "15"}},
		`{"source":"desktop"}`,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if gotPath != "/v1/master/library/tv/15/episodes/0/3/bad-title" {
		t.Fatalf("path %s", gotPath)
	}
	if got["title"] != "Show" || got["episodeTitle"] != "Special" || got["source"] != "desktop" || got["year"] != float64(2019) {
		t.Fatalf("body %#v", got)
	}
}
