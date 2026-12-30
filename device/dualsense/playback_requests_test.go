package dualsense

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Alia5/VIIPER/device"
	"github.com/Alia5/VIIPER/usb"
)

// Replay measured short cycles on an explicit clock, independent of host
// scheduling. Each stop must follow a start and real PCM in the same window.
func recordShortCycle(h *playbackHistory, r *playbackRequests, at uint64) {
	h.selectAlt(r, at, r.count+2, false, true, 0)
	h.record(at+1659, playbackFirst, r.count+1, 0)
	h.selectAlt(r, at+22847, r.count+2, true, false, 0)
}

func TestPlaybackRequestsRejectFalseEighthCycle(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason usb.InterfaceResetReason
		kind   uint64
	}{
		{"configuration", usb.InterfaceResetConfiguration, requestConfigure},
		{"disconnect", usb.InterfaceResetDisconnect, requestDisconnect},
		{"active reselect", 0, requestReselectActive},
		{"inactive reselect", 0, requestReselectInactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var h playbackHistory
			var r playbackRequests
			at := uint64(1_000_000)
			for range restartBurstMinimum - 1 {
				recordShortCycle(&h, &r, at)
				at += 34008
			}
			active := tc.kind != requestReselectInactive
			if active {
				h.selectAlt(&r, at, r.count+2, false, true, 0)
				h.record(at+1659, playbackFirst, r.count+1, 0)
			}
			h.selectAlt(&r, at+3000, r.count+2, active, tc.kind == requestReselectActive, tc.reason)
			if r.rows[r.count-1][1] != tc.kind {
				t.Fatal("wrong USB request kind")
			}
			if tc.kind == requestReselectActive {
				h.record(at+4200, playbackFirst, r.count+1, 0)
				h.selectAlt(&r, at+22847, r.count+2, true, false, 0)
			}
			if h.restarts.cycles != restartBurstMinimum-1 || h.restarts.streak != 0 || h.restarts.bursts != 0 || r.firstCount != 0 {
				t.Fatalf("invalid cycle counted: %+v", h.restarts)
			}
			recordShortCycle(&h, &r, at+34008)
			if h.restarts.streak != 1 {
				t.Fatal("new streak did not start cleanly")
			}
		})
	}
}

func TestFirstPlaybackBurstSnapshot(t *testing.T) {
	for _, prefill := range []int{0, 1012, 1028} {
		var h playbackHistory
		var r playbackRequests
		out := map[string]any{}
		r.describe(out)
		if len(out["speakerUsbFirstBurstRequests"].([][3]uint64)) != 0 ||
			out["speakerUsbFirstBurstStartUs"] != uint64(0) || out["speakerUsbFirstBurstTriggerUs"] != uint64(0) {
			t.Fatal("unexpected initial snapshot")
		}
		for i := range prefill {
			r.record(1+uint64(i), requestClearHalt, r.count+2)
		}
		h.selectAlt(&r, 5000, r.count+2, false, false, 0)
		h.selectAlt(&r, 6000, r.count+2, false, true, 0)
		h.selectAlt(&r, 7000, r.count+2, true, true, 0)
		h.selectAlt(&r, 8000, r.count+2, true, false, usb.InterfaceResetConfiguration)
		h.selectAlt(&r, 9000, r.count+2, false, false, usb.InterfaceResetDisconnect)
		const start = uint64(1_000_000)
		const trigger = start + (restartBurstMinimum-1)*34008 + 22847
		for i := range uint64(restartBurstMinimum) {
			recordShortCycle(&h, &r, start+i*34008)
		}
		r.describe(out)
		burst := out["speakerUsbFirstBurstRequests"].([][3]uint64)
		n := len(burst)
		if n != min(64, prefill+21) || out["speakerUsbFirstBurstStartUs"] != start ||
			out["speakerUsbFirstBurstTriggerUs"] != trigger || burst[n-1][2] != r.count+1 {
			t.Fatalf("missing trigger, prefill=%d: %v", prefill, burst)
		}
		for i, kind := range []uint64{7, 1, 6, 4, 5} {
			if burst[n-21+i][1] != kind {
				t.Fatalf("wrong prelude: %v", burst)
			}
		}
		before := slices.Clone(burst)
		burst[0][0] = 0 // A reader cannot mutate the retained history.
		for i := range uint64(1040) {
			recordShortCycle(&h, &r, 10_000_000+i*34008)
		}
		r.describe(out)
		if h.restarts.bursts != 2 || !slices.Equal(before, out["speakerUsbFirstBurstRequests"].([][3]uint64)) ||
			out["speakerUsbFirstBurstStartUs"] != start || out["speakerUsbFirstBurstTriggerUs"] != trigger ||
			out["speakerUsbRequests"].([][3]uint64)[0][0] < 10_000_000 {
			t.Fatal("first burst was lost or rolling history stopped advancing")
		}
	}
}

func TestPlaybackRequestsTrackExplicitChangesAndImplicitResets(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("QPC unavailable")
	}
	for _, edge := range []bool{false, true} {
		d, _ := newRearIntegrationDevice(t, true, edge)
		d.SetInterfaceAltSetting(InterfaceMicrophone, 1)
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
		d.ResetEndpoint(EndpointHapticsAudioOut)
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
		d.ResetInterfaceAltSetting(InterfaceHapticsAudio, usb.InterfaceResetConfiguration)
		d.ResetInterfaceAltSetting(InterfaceHapticsAudio, usb.InterfaceResetDisconnect)

		out := d.GetDeviceSpecificArgs()
		if out["speakerUsbActivations"] != uint64(2) || out["speakerUsbDeactivations"] != uint64(1) ||
			out["speakerUsbReselections"] != uint64(2) || out["speakerUsbConfigurationResets"] != uint64(1) ||
			out["speakerUsbDisconnectResets"] != uint64(1) || out["speakerPipeResets"] != uint64(1) ||
			out["speakerUsbRequestCount"] != uint64(8) || out["speakerInterfaceActive"] != false {
			t.Fatal(out)
		}
		rows := out["speakerUsbRequests"].([][3]uint64)
		events := out["speakerEvents"].([][4]uint64)
		if len(rows) != 8 || len(events) != 8 {
			t.Fatalf("requests=%d events=%d", len(rows), len(events))
		}
		for i, kind := range []uint64{1, 1, 3, 2, 2, 1, 4, 5} {
			if rows[i][1] != kind || rows[i][2] != uint64(i+2) ||
				rows[i][0] != events[i][0] || rows[i][2] != events[i][2] {
				t.Fatal(rows, events)
			}
		}
	}
}

func TestPlaybackRequestsRapidReactivationPreservesGenerationBoundaries(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("QPC unavailable")
	}
	d, err := New(&device.CreateOptions{DeviceSpecific: `{"playbackDiagnostics":true}`})
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]byte, USBHapticsAudioPacketSize)
	const ep = EndpointHapticsAudioOut
	for range 1040 {
		old := d.IsoOutGeneration(ep)
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
		current := d.IsoOutGeneration(ep)
		if d.HandleIsoOutTransfer(ep, old, pcm) || !d.HandleIsoOutTransfer(ep, current, pcm) {
			t.Fatal("unexpected PCM admission after activation")
		}
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
		if d.HandleIsoOutTransfer(ep, current, pcm) || d.HandleIsoOutTransfer(ep, d.IsoOutGeneration(ep), pcm) {
			t.Fatal("inactive endpoint accepted PCM")
		}
	}
	out := d.GetDeviceSpecificArgs()
	rows := out["speakerUsbRequests"].([][3]uint64)
	if len(rows) != 1024 || out["speakerUsbRequestCount"] != uint64(2080) || out["speakerTransfers"] != uint64(1040) ||
		out["speakerUsbActivations"] != uint64(1040) || out["speakerUsbDeactivations"] != uint64(1040) ||
		out["speakerUsbReselections"] != uint64(0) || out["speakerPipeResets"] != uint64(0) {
		t.Fatal("request wrap changed lifetime counters or transfer count")
	}
	for i, row := range rows {
		if row[0] == 0 || i > 0 && rows[i-1][0] > row[0] || row[1] != uint64(i%2+1) || row[2] != uint64(1058+i) {
			t.Fatalf("request %d out of sequence: %v", i, row)
		}
	}
	if b, err := json.Marshal(rows); err != nil || len(b) > 48*1024 {
		t.Fatalf("request snapshot length=%d err=%v", len(b), err)
	}
}

func TestPlaybackRequestsDisabledAndHIDOnly(t *testing.T) {
	d, _ := newRearIntegrationDevice(t, false, false)
	if _, ok := d.GetDeviceSpecificArgs()["speakerUsbRequests"]; ok || d.playbackRequests != nil {
		t.Fatal("legacy client enabled diagnostics")
	}
	for _, edge := range []bool{false, true} {
		create := (&dshandler{gamepadOnly: true}).CreateDevice
		if edge {
			create = (&dsedgehandler{gamepadOnly: true}).CreateDevice
		}
		dev, err := create(&device.CreateOptions{DeviceSpecific: `{"playbackDiagnostics":true}`})
		if err != nil {
			t.Fatal(err)
		}
		hid := dev.(*DualSense)
		defer releaseRearConverterTestIdentity(hid)
		for _, iface := range hid.GetDescriptor().Interfaces {
			id := iface.Descriptor.BInterfaceNumber
			if iface.Descriptor.BInterfaceClass != 3 {
				t.Fatal("unexpected interface on gamepad-only device")
			}
			hid.ResetInterfaceAltSetting(id, usb.InterfaceResetConfiguration)
			hid.ResetInterfaceAltSetting(id, usb.InterfaceResetDisconnect)
		}
		if hostMediaClockAvailable() && hid.GetDeviceSpecificArgs()["speakerUsbRequestCount"] != uint64(0) {
			t.Fatal("HID-only connection fabricated an audio transition")
		}
	}
}
