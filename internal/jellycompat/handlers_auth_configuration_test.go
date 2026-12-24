package jellycompat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/Silo-Server/silo-server/internal/config"
)

func TestUserConfigurationRoundTrip(t *testing.T) {
	store := newJellycompatUserStore(t)
	handler := NewAuthHandler(func() *config.Config {
		return &config.Config{}
	}, nil, nil)
	handler.users = compatTestUserStoreProvider{store: store}

	session := &Session{
		StreamAppUserID: 1,
		ProfileID:       "profile-1",
		PseudoUserID:    PseudoUserID(1, "profile-1"),
		Username:        "Pawdad",
	}
	userID := session.PseudoUserID.String()

	newRequest := func(method, id, body string) *http.Request {
		req := httptest.NewRequest(method, "/Users/"+id+"/Configuration", strings.NewReader(body))
		routeCtx := chi.NewRouteContext()
		routeCtx.URLParams.Add("id", id)
		ctx := context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx)
		ctx = context.WithValue(ctx, compatSessionKey, session)
		return req.WithContext(ctx)
	}

	rec := httptest.NewRecorder()
	handler.HandleUpdateUserConfiguration(rec, newRequest(http.MethodPost, userID, `{
		"AudioLanguagePreference": "eng",
		"PlayDefaultAudioTrack": false,
		"RememberAudioSelections": true,
		"RememberSubtitleSelections": false,
		"EnableNextEpisodeAutoPlay": false,
		"CastReceiverId": "silo",
		"GroupedFolders": null
	}`))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("update status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.HandleUserByID(rec, newRequest(http.MethodGet, userID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("get user status = %d body=%s", rec.Code, rec.Body.String())
	}
	var user userDTOResponse
	if err := json.NewDecoder(rec.Body).Decode(&user); err != nil {
		t.Fatalf("decode user: %v", err)
	}
	if user.Configuration["AudioLanguagePreference"] != "eng" {
		t.Fatalf("AudioLanguagePreference = %v", user.Configuration["AudioLanguagePreference"])
	}
	if user.Configuration["PlayDefaultAudioTrack"] != false {
		t.Fatalf("PlayDefaultAudioTrack = %v", user.Configuration["PlayDefaultAudioTrack"])
	}
	if user.Configuration["CastReceiverId"] != "silo" {
		t.Fatalf("CastReceiverId = %v", user.Configuration["CastReceiverId"])
	}
	if user.Configuration["EnableNextEpisodeAutoPlay"] != false {
		t.Fatalf("EnableNextEpisodeAutoPlay = %v", user.Configuration["EnableNextEpisodeAutoPlay"])
	}
	folders, ok := user.Configuration["GroupedFolders"].([]any)
	if !ok || len(folders) != 0 {
		t.Fatalf("GroupedFolders = %#v, want empty array", user.Configuration["GroupedFolders"])
	}
	if user.Configuration["SubtitleMode"] != "Smart" {
		t.Fatalf("SubtitleMode = %v, want default Smart", user.Configuration["SubtitleMode"])
	}

	rec = httptest.NewRecorder()
	handler.HandleUpdateUserConfiguration(rec, newRequest(http.MethodPost, PseudoUserID(1, "other").String(), `{"AudioLanguagePreference":"spa"}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("other user status = %d, want 404", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/Users/"+userID+"/Configuration", strings.NewReader(`{"AudioLanguagePreference":"spa"}`))
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", userID)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
	rec = httptest.NewRecorder()
	handler.HandleUpdateUserConfiguration(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", rec.Code)
	}
}
