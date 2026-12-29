package dualsense

import (
	"encoding/json"
	"testing"

	"github.com/Alia5/VIIPER/device"
	"github.com/Alia5/VIIPER/usb"
)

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
