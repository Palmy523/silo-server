package handlers

import (
	"testing"

	apimw "github.com/Silo-Server/silo-server/internal/api/middleware"
	"github.com/Silo-Server/silo-server/internal/auth"
	"github.com/Silo-Server/silo-server/internal/clientip"
	"github.com/Silo-Server/silo-server/internal/playback"
)

// A start whose transcode never becomes ready never reached the viewer: it
// leaves no history row (which would show a zero-second transcode with no
// targets) and no live session, and the client retries under a new one.
func TestFailedStartLeavesNoHistoryRow(t *testing.T) {
	handler, _, _, startRequest := subtitleBlockedHDRFixtureV3(t)
	handler.PlaybackConfig = playbackTestConfig(writePlaybackTestFFmpegAlwaysFailing(t), t.TempDir())
	admin := &recordingPlaybackAdminStore{}
	handler.AdminStore = admin
	manager := handler.sessionMgr.(*playback.SessionManager)
	startRequest.ClientFeatures = append(startRequest.ClientFeatures, playback.FeatureBufferingQualityV1)
	startRequest.BandwidthEstimateKbps = new(2000)
	startRequest.BandwidthEstimateSource = playback.BandwidthEstimateProbeV3

	caller := PlaybackCaller{UserID: 7, ProfileID: "profile-1", InstallationID: serviceInstallation, ConnectionDeviceID: "tv-1"}
	ctx := apimw.SetProfileID(apimw.SetClaims(t.Context(), &auth.Claims{UserID: 7, Role: "user", TokenType: auth.TokenTypeAccess}), "profile-1")
	ctx = clientip.SetContext(ctx, "192.168.1.10")
	handler.InstallationID = serviceInstallation
	started, err := handler.StartPlaybackV2(ctx, caller, startRequest)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.PlaybackPlan != nil || started.Terminal == nil {
		t.Fatalf("start with a failing encoder = plan %+v terminal %+v, want a terminal answer", started.PlaybackPlan, started.Terminal)
	}
	if len(admin.history) != 0 {
		t.Fatalf("failed start recorded history %+v, want none", admin.history)
	}
	if sessions := manager.AllSessions(); len(sessions) != 0 {
		t.Fatalf("failed start left %d live sessions", len(sessions))
	}
}
