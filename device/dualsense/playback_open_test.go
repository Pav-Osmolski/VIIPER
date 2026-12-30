package dualsense

import (
	"github.com/Alia5/VIIPER/device"
	"testing"
)

func TestPlaybackOpenRetainsFirstSelectionAfterBurst(t *testing.T) {
	var o playbackOpen
	o.selectAlt(10, 1, 2, false)
	o.transfer(12, 2, 7, false)
	o.selectAlt(20, 0, 3, false)
	o.selectAlt(30, 1, 4, true)
	o.transfer(31, 4, 384, true)
	for i := uint64(0); i < 1100; i++ {
		o.selectAlt(32+i*2, 1, 5+i, true)
		o.transfer(33+i*2, 5+i, 768, true)
	}
	if o.first != 31 || o.firstBytes != 384 || o.selected != 10 || o.firstAlt != 1 || o.firstGeneration != 2 ||
		o.badFrames != 1 || o.empty != 1 || o.waiting != 0 || o.selectedWithoutSink != 1 || o.withoutSink != 0 {
		t.Fatal(o)
	}
}

func TestPlaybackOpenAcrossStreamsAndReset(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("host clock unavailable")
	}
	for _, edge := range []bool{false, true} {
		for _, opts := range []string{"{}", `{"playbackDiagnostics":true}`, `{"hapticsConverter":"sony-bt-wdl-sinc64-v1"}`} {
			create := (&dshandler{physicalInputMetadata: true}).CreateDevice
			if edge {
				create = (&dsedgehandler{physicalInputMetadata: true}).CreateDevice
			}
			obj, err := create(&device.CreateOptions{DeviceSpecific: opts})
			if err != nil {
				t.Fatal(err)
			}
			d := obj.(*DualSense)
			defer releaseRearConverterTestIdentity(d)
			d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
			stale := d.IsoOutGeneration(EndpointHapticsAudioOut)
			d.ResetEndpoint(EndpointHapticsAudioOut)
			pcm := make([]byte, USBHapticsAudioPacketSize)
			if d.HandleIsoOutTransfer(EndpointHapticsAudioOut, stale, pcm) || d.playbackHistory.open.first != 0 {
				t.Fatal("old epoch counted")
			}
			d.handleHapticsAudioOut(pcm)
			attach := func(generation uint64) {
				d.setV5OutputCallbacks(generation, nil, func(OutputState, []byte, uint64) {}, nil, nil)
			}
			attach(1)
			attach(2)
			d.setV5OutputCallbacks(1, nil, nil, nil, nil)
			d.handleHapticsAudioOut(pcm)
			d.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
			args := d.GetDeviceSpecificArgs()
			if opts == "{}" {
				if args["speakerCreatedUs"] != nil || d.playbackSink.attached.Load() {
					t.Fatal("instrumented default stream")
				}
				continue
			}
			o := d.playbackHistory.open
			if o.created == 0 || o.selected < o.created || o.first < o.selected || o.firstBytes != 384 || o.empty != 0 ||
				o.withoutSink != 1 || !d.playbackSink.attached.Load() || args["speakerCallbackUs"].(uint64) < o.first ||
				args["speakerWireChannels"] != 4 || args["speakerWireBits"] != 16 || args["speakerWireRate"] != 48000 {
				t.Fatalf("edge=%v %s: %+v", edge, opts, o)
			}
			d.setV5OutputCallbacks(2, nil, nil, nil, nil)
			if d.playbackSink.attached.Load() {
				t.Fatal("detached sink counted as ready")
			}
		}
	}
}

// A stream reconnect reuses the device, an intentional virtual controller
// restart replaces it. Late unregistration must not cross either boundary.
func TestPlaybackRestartIsolatesVirtualControllers(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("host clock unavailable")
	}
	for _, edge := range []bool{false, true} {
		for _, opts := range []string{`{"playbackDiagnostics":true}`, `{"hapticsConverter":"sony-bt-wdl-sinc64-v1"}`} {
			create := (&dshandler{physicalInputMetadata: true}).CreateDevice
			if edge {
				create = (&dsedgehandler{physicalInputMetadata: true}).CreateDevice
			}
			newPad := func() *DualSense {
				obj, err := create(&device.CreateOptions{DeviceSpecific: opts})
				if err != nil {
					t.Fatal(err)
				}
				pad := obj.(*DualSense)
				t.Cleanup(func() { releaseRearConverterTestIdentity(pad) })
				return pad
			}
			bind := func(d *DualSense, generation uint64) {
				d.setV5OutputCallbacks(generation, nil, func(OutputState, []byte, uint64) {}, nil, nil)
			}
			old := newPad()
			bind(old, 1)
			old.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
			for i := 0; i < 1100; i++ {
				old.handleHapticsAudioOut(make([]byte, USBHapticsAudioPacketSize))
			}
			bind(old, 2)
			old.setV5OutputCallbacks(1, nil, nil, nil, nil)
			args := old.GetDeviceSpecificArgs()
			if args["speakerCallbackBindings"] != uint64(2) || args["speakerInterfaceStarts"] != uint64(1) ||
				args["speakerShortCycles"] != uint64(0) || !old.playbackSink.attached.Load() {
				t.Fatalf("confused transport and USB restarts: %v", args)
			}
			old.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
			next := newPad()
			bind(next, 1)
			old.setV5OutputCallbacks(2, nil, nil, nil, nil)
			fresh := next.GetDeviceSpecificArgs()
			if fresh["speakerCallbackBindings"] != uint64(1) || fresh["speakerInterfaceStarts"] != uint64(0) ||
				fresh["speakerFirstPCMUs"] != uint64(0) || fresh["speakerEventCount"] != uint64(0) ||
				!next.playbackSink.attached.Load() || old.playbackSink.attached.Load() {
				t.Fatalf("history or callbacks crossed devices: %v", fresh)
			}
		}
	}
}
