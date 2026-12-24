package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Silo-Server/silo-server/internal/catalog"
	"github.com/Silo-Server/silo-server/internal/models"
)

// HandleFlagPipelineBadTitle asks the Silo pipeline to flag one movie for review (REQ-20).
// The archive stays until an operator starts redownload from Full Library or Pipeline overview.
func HandleFlagPipelineBadTitle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "tmdbId"))
	if err != nil || id <= 0 {
		writePipelineJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid tmdb id"})
		return
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("SILO_PIPELINE_URL")), "/")
	if base == "" {
		writePipelineJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "SILO_PIPELINE_URL is not set",
		})
		return
	}
	report := readPipelineReport(r)
	payload, _ := json.Marshal(map[string]string{
		"source": "desktop",
		"reason": report.Reason,
		"note":   report.Note,
	})
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	suffix := "/bad-title"
	if report.Kind == "subtitle" || strings.Contains(r.URL.Path, "subtitle-report") {
		suffix = "/subtitle-report"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/master/library/movies/"+strconv.Itoa(id)+suffix, bytes.NewReader(payload))
	if err != nil {
		writePipelineJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(os.Getenv("SILO_PIPELINE_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writePipelineJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil {
			if text, ok := parsed["error"].(string); ok && text != "" {
				msg = text
			}
		}
		if msg == "" {
			msg = resp.Status
		}
		writePipelineJSON(w, resp.StatusCode, map[string]string{"error": msg})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if len(raw) == 0 {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "tmdbId": id})
		return
	}
	_, _ = w.Write(raw)
}

type episodeBadTitleLookup interface {
	GetByID(ctx context.Context, contentID string) (*models.Episode, error)
}

type seriesBadTitleLookup interface {
	GetByID(ctx context.Context, contentID string) (*models.MediaItem, error)
}

// HandleFlagPipelineEpisodeBadTitle flags one episode for review (REQ-20.1).
// The file stays until an operator starts regrab from Pipeline overview.
func HandleFlagPipelineEpisodeBadTitle(w http.ResponseWriter, r *http.Request, episodes episodeBadTitleLookup, series seriesBadTitleLookup) {
	if episodes == nil || series == nil {
		writePipelineJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "catalog is not available"})
		return
	}
	contentID := strings.TrimSpace(chi.URLParam(r, "contentId"))
	if contentID == "" {
		writePipelineJSON(w, http.StatusBadRequest, map[string]string{"error": "missing episode"})
		return
	}
	episode, err := episodes.GetByID(r.Context(), contentID)
	if err != nil {
		if errors.Is(err, catalog.ErrEpisodeNotFound) {
			writePipelineJSON(w, http.StatusNotFound, map[string]string{"error": "episode not found"})
			return
		}
		writePipelineJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if episode == nil || episode.SeasonNumber < 0 || episode.EpisodeNumber <= 0 {
		writePipelineJSON(w, http.StatusBadRequest, map[string]string{"error": "episode has no season and episode number"})
		return
	}
	show, err := series.GetByID(r.Context(), episode.SeriesID)
	if err != nil {
		if errors.Is(err, catalog.ErrItemNotFound) {
			writePipelineJSON(w, http.StatusNotFound, map[string]string{"error": "series not found"})
			return
		}
		writePipelineJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if show == nil {
		writePipelineJSON(w, http.StatusNotFound, map[string]string{"error": "series not found"})
		return
	}
	tmdbID, err := strconv.Atoi(strings.TrimSpace(show.TmdbID))
	if err != nil || tmdbID <= 0 {
		writePipelineJSON(w, http.StatusBadRequest, map[string]string{"error": "this show has no TMDB id, so the pipeline cannot flag it"})
		return
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("SILO_PIPELINE_URL")), "/")
	if base == "" {
		writePipelineJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "SILO_PIPELINE_URL is not set"})
		return
	}
	report := readPipelineReport(r)
	source := "desktop"
	if text := strings.TrimSpace(report.Source); text != "" {
		source = text
	}
	payload, _ := json.Marshal(map[string]any{
		"source":       source,
		"reason":       report.Reason,
		"note":         report.Note,
		"title":        show.Title,
		"year":         show.Year,
		"episodeTitle": episode.Title,
	})
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	suffix := "/bad-title"
	if report.Kind == "subtitle" || strings.Contains(r.URL.Path, "subtitle-report") {
		suffix = "/subtitle-report"
	}
	endpoint := base + "/v1/master/library/tv/" + strconv.Itoa(tmdbID) +
		"/episodes/" + strconv.Itoa(episode.SeasonNumber) + "/" + strconv.Itoa(episode.EpisodeNumber) + suffix
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		writePipelineJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(os.Getenv("SILO_PIPELINE_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writePipelineJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil {
			if text, ok := parsed["error"].(string); ok && text != "" {
				msg = text
			}
		}
		if msg == "" {
			msg = resp.Status
		}
		writePipelineJSON(w, resp.StatusCode, map[string]string{"error": msg})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if len(raw) == 0 {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "tmdbId": tmdbID})
		return
	}
	_, _ = w.Write(raw)
}

type pipelineReportBody struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

func readPipelineReport(r *http.Request) pipelineReportBody {
	var body pipelineReportBody
	if r != nil && r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
	}
	body.Kind = strings.ToLower(strings.TrimSpace(body.Kind))
	body.Reason = strings.TrimSpace(body.Reason)
	body.Note = strings.TrimSpace(body.Note)
	return body
}

func writePipelineJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
