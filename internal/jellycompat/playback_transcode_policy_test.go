package jellycompat

import (
	"context"
	"testing"

	"github.com/Silo-Server/silo-server/internal/config"
	"github.com/Silo-Server/silo-server/internal/playback"
)

type stubTranscodingPolicyChecker struct {
	err error
}

func (s stubTranscodingPolicyChecker) CheckTranscodingAllowed(context.Context, int, bool) error {
	return s.err
}

func TestSuppressCompatTranscodingClearsHLSOffer(t *testing.T) {
	source := PlaybackMediaSource{
		SupportsTranscoding: true,
		SupportsDirectPlay:  true,
		HLSRemux:            true,
		TranscodeAudio:      true,
	}
	got := suppressCompatTranscoding(source)
	if got.SupportsTranscoding {
		t.Fatal("expected SupportsTranscoding false")
	}
	if got.HLSRemux || got.TranscodeAudio {
		t.Fatal("expected remux/transcode flags cleared")
	}
	if !got.SupportsDirectPlay {
		t.Fatal("expected direct play preserved")
	}
}

func TestCompatTranscodingPermittedRespectsServerGate(t *testing.T) {
	h := &PlaybackHandler{
		PlaybackConfig: func() config.PlaybackConfig {
			return config.PlaybackConfig{TranscodeEnabled: false}
		},
		sessionMgr: stubTranscodingPolicyChecker{},
	}
	if h.compatTranscodingPermitted(context.Background(), 1) {
		t.Fatal("expected transcode disabled when server gate is off")
	}
}

func TestCompatTranscodingPermittedRespectsUserPolicy(t *testing.T) {
	h := &PlaybackHandler{
		PlaybackConfig: func() config.PlaybackConfig {
			return config.PlaybackConfig{TranscodeEnabled: true}
		},
		sessionMgr: stubTranscodingPolicyChecker{err: playback.ErrTranscodingDisabled},
	}
	if h.compatTranscodingPermitted(context.Background(), 1) {
		t.Fatal("expected transcode disabled when user policy rejects it")
	}
}

func TestCompatTranscodingPermittedAllowsWhenPolicyOK(t *testing.T) {
	h := &PlaybackHandler{
		PlaybackConfig: func() config.PlaybackConfig {
			return config.PlaybackConfig{TranscodeEnabled: true}
		},
		sessionMgr: stubTranscodingPolicyChecker{err: nil},
	}
	if !h.compatTranscodingPermitted(context.Background(), 1) {
		t.Fatal("expected transcode permitted")
	}
}
