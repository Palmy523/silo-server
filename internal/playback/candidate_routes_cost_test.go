package playback

import "testing"

// TestHLSStreamFitsItsBudgetV3: the video -maxrate sized for a budget keeps
// the stream as delivered, with the measured MPEG-TS and encoder costs,
// within that budget. Katy's 800 kbps learned limit budgets 640 kbps: the
// encode that delivered 755 kbps on 2026-12-28 had a 456 kbps maxrate and
// 152 kbps of audio; it now gets 400 and 160.
func TestHLSStreamFitsItsBudgetV3(t *testing.T) {
	if got := hlsVideoKbpsWithinV3(640, 160); got != 400 {
		t.Fatalf("video within 640 with 160 audio = %d, want 400", got)
	}
	for _, total := range []int{400, 640, 1635, 3000, 6000, 20000} {
		audio := min(192, max(64, total/4))
		video := hlsVideoKbpsWithinV3(total, audio)
		delivered := video*hlsVideoCostPercentV3/100 + audio*hlsAudioCostPercentV3/100
		if delivered > total || delivered < total-3 {
			t.Errorf("budget %d: video %d + audio %d delivers %d", total, video, audio, delivered)
		}
	}
}
