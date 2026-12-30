package dualsense

import "testing"

func TestPlaybackRestartPBZPattern(t *testing.T) {
	var h playbackHistory
	for i := uint64(0); i < 1040; i++ {
		at := 1_000_000 + i*34008
		h.record(at, playbackStart, 2*i+1, 0)
		h.record(at+1659, playbackFirst, 2*i+1, 0)
		h.record(at+22847, playbackStop, 2*i+2, 0)
		if h.restarts.streak != i+1 || (i < 7) != (h.restarts.bursts == 0) {
			t.Fatalf("cycle %d: %+v", i, h.restarts)
		}
	}
	var out = map[string]any{}
	h.restarts.describe(out)
	if out["speakerRestartBursts"] != uint64(1) || out["speakerRestartPeak"] != uint64(1040) || out["speakerRestartThreshold"] != uint64(8) || out["speakerShortCycles"] != uint64(1040) || out["speakerRestartLastUs"] != uint64(1_000_000+1039*34008+22847) || len(h.snapshot()) != 64 {
		t.Fatal(out)
	}
	h.record(90_000_000, playbackStart, 2081, 0)
	if h.restarts.streak != 0 || h.restarts.peak != 1040 {
		t.Fatal("stale streak")
	}
}

func TestPlaybackRestartRejectsNonCycles(t *testing.T) {
	for _, reason := range []string{"initOnly", "reselect", "duplicateStop", "pipe", "gap", "longOn", "longOff", "slow", "backwards"} {
		t.Run(reason, func(t *testing.T) {
			var r playbackRestarts
			for i := uint64(0); i < 100; i++ {
				step, duration := uint64(34_000), uint64(23_000)
				if reason == "longOn" {
					step, duration = 133_000, 110_000
				}
				if reason == "longOff" {
					step = 110_000
				}
				if reason == "slow" {
					step, duration = 130_000, 90_000
				}
				at := 10_000 + i*step
				r.record(at, playbackStart)
				if reason != "initOnly" {
					r.record(at+1000, playbackFirst)
				}
				switch reason {
				case "reselect":
					r.record(at+3000, playbackStart)
				case "pipe":
					r.record(at+3000, playbackPipeReset)
				case "gap":
					r.record(at+3000, playbackGap)
				case "backwards":
					duration = 0
				}
				r.record(at+duration, playbackStop)
				if reason == "duplicateStop" {
					r.record(at+duration+500, playbackStop)
				}
			}
			if r.bursts != 0 || r.streak > 1 {
				t.Fatal(r)
			}
		})
	}
}

func TestPlaybackRestartDiagnosticsIsolated(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("QPC unavailable")
	}
	a, _ := newRearIntegrationDevice(t, true, false)
	b, _ := newRearIntegrationDevice(t, true, true)
	for _, d := range []*DualSense{a, b} {
		for i := uint64(0); i < 9; i++ {
			at := 1_000_000 + i*34_000
			d.playbackHistory.record(at, playbackStart, i, 0)
			d.playbackHistory.record(at+1000, playbackFirst, i, 0)
			d.playbackHistory.record(at+23000, playbackStop, i, 0)
		}
		d.SetInterfaceAltSetting(InterfaceMicrophone, 1)
		out := d.GetDeviceSpecificArgs()
		if out["speakerRestartStreak"] != uint64(9) || out["speakerRestartBursts"] != uint64(1) {
			t.Fatal(out)
		}
		if d == a && b.GetDeviceSpecificArgs()["speakerRestartBursts"] != uint64(0) {
			t.Fatal("state leaked across devices")
		}
		d.ResetEndpoint(EndpointHapticsAudioOut)
		if d.GetDeviceSpecificArgs()["speakerRestartStreak"] != uint64(0) {
			t.Fatal("stale after reset")
		}
	}
}
