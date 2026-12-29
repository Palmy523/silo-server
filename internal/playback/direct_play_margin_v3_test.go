package playback

import "testing"

func planDirectPlayMarginV3(t *testing.T, req StartRequestV3, bitrateKbps, width, height int, resolution string) PlannerResultV3 {
	t.Helper()
	file := cellularCapFixtureFileV3(bitrateKbps, width, height, "hevc", resolution)
	return PlanPlaybackV3(PlannerInputV3{
		Request:         req,
		RequestedFile:   file,
		EffectiveFile:   file,
		AudioTrackIndex: 0,
		Settings:        PlannerSettingsV3{TranscodeEnabled: true, Allow4KTranscode: true},
		Registry:        testTransformationRegistryV3(),
	})
}

func TestAutoPlaysAnOriginalWithinTheWholeEstimateV3(t *testing.T) {
	req := cellularCapDirectPlayRequestV3()
	req.BandwidthEstimateKbps = new(10_000)

	quality := ResolveQualityPolicyV3(req, SourceDescriptorV3{Width: 1920, Height: 1080, BitrateKbps: 9_500, VideoCodec: "hevc"})
	if !quality.PreservesSource || quality.RequiresTranscode || quality.Reason == qualityReasonBandwidthLimitV3 {
		t.Fatalf("95%% of the estimate = %#v, want the source kept", quality)
	}
	res := planDirectPlayMarginV3(t, req, 9_500, 1920, 1080, "1080p")
	if res.Plan == nil || res.Plan.Delivery != DeliveryOriginalHTTPV3 {
		t.Fatalf("9.5 Mbps source on a 10 Mbps estimate = %s, want direct play", ExplainPlannerResultV3(res))
	}

	quality = ResolveQualityPolicyV3(req, SourceDescriptorV3{Width: 1920, Height: 1080, BitrateKbps: 10_000, VideoCodec: "hevc"})
	if !quality.PreservesSource {
		t.Fatalf("source at the estimate = %#v, want the source kept", quality)
	}
}

func TestAutoEncodesAnOriginalOverTheEstimateWithinItsBudgetV3(t *testing.T) {
	req := cellularCapDirectPlayRequestV3()
	req.BandwidthEstimateKbps = new(10_000)

	quality := ResolveQualityPolicyV3(req, SourceDescriptorV3{Width: 1920, Height: 1080, BitrateKbps: 10_500, VideoCodec: "hevc"})
	if quality.PreservesSource || !quality.RequiresTranscode || quality.Reason != qualityReasonBandwidthLimitV3 || quality.BudgetKbps != 8_000 {
		t.Fatalf("105%% of the estimate = %#v, want an encode within the 8000 kbps budget", quality)
	}
	res := planDirectPlayMarginV3(t, req, 10_500, 1920, 1080, "1080p")
	if res.Plan == nil || res.Plan.Delivery != DeliveryTranscodeHLSV3 {
		t.Fatalf("10.5 Mbps source on a 10 Mbps estimate = %s, want an HLS transcode", ExplainPlannerResultV3(res))
	}
	if kbps := res.Plan.EffectiveRecipe.BitrateKbps; kbps == nil || *kbps <= 0 || *kbps > 8_000 {
		t.Fatalf("encode bitrate = %v kbps, want <= 8000", kbps)
	}
}

func TestAutoDeviceEncodeKeepsTheEightyPercentBudgetV3(t *testing.T) {
	req := cellularCapDirectPlayRequestV3()
	req.Capabilities.MaxResolution = "1080p"
	req.BandwidthEstimateKbps = new(10_000)

	// The source is within the estimate, but the device cannot take 2160p.
	quality := ResolveQualityPolicyV3(req, SourceDescriptorV3{Width: 3840, Height: 2160, BitrateKbps: 9_000, VideoCodec: "hevc"})
	if quality.PreservesSource || quality.BudgetKbps != 8_000 || quality.Height > 1080 {
		t.Fatalf("device-forced encode = %#v, want 1080p or lower within the 8000 kbps budget", quality)
	}
	res := planDirectPlayMarginV3(t, req, 9_000, 3840, 2160, "2160p")
	if res.Plan == nil || res.Plan.Delivery != DeliveryTranscodeHLSV3 {
		t.Fatalf("2160p source on a 1080p device = %s, want an HLS transcode", ExplainPlannerResultV3(res))
	}
	if kbps := res.Plan.EffectiveRecipe.BitrateKbps; kbps == nil || *kbps <= 0 || *kbps > 8_000 {
		t.Fatalf("encode bitrate = %v kbps, want <= 8000", kbps)
	}
}

func TestAutoCodecConversionOfAKeptSourceKeepsTheEightyPercentBudgetV3(t *testing.T) {
	req := cellularCapDirectPlayRequestV3()
	req.BandwidthEstimateKbps = new(10_000)
	req.Capabilities.CodecsVideo = []string{"h264"}
	req.Capabilities.CodecsVideoHardware = []string{"h264"}
	req.Capabilities.VideoDecode = req.Capabilities.VideoDecode[1:]
	original := req.ClientPlaybackContext.Deliveries[DeliveryClassOriginalHTTPV3]
	original.VideoCodecs = []string{"h264"}
	req.ClientPlaybackContext.Deliveries[DeliveryClassOriginalHTTPV3] = original

	res := planDirectPlayMarginV3(t, req, 9_500, 1920, 1080, "1080p")
	if res.Plan == nil || res.Plan.Delivery != DeliveryTranscodeHLSV3 {
		t.Fatalf("HEVC source on an H.264-only device = %s, want an HLS transcode", ExplainPlannerResultV3(res))
	}
	if kbps := res.Plan.EffectiveRecipe.BitrateKbps; kbps == nil || *kbps <= 0 || *kbps > 8_000 {
		t.Fatalf("conversion bitrate = %v kbps, want <= 8000", kbps)
	}
}
