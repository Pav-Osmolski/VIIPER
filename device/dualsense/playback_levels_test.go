package dualsense

import (
	"encoding/binary"
	"testing"

	"github.com/Alia5/VIIPER/device"
)

func TestPlaybackDiagnosticsLeaveUSBConversionAndProtocolAlone(t *testing.T) {
	for _, edge := range []bool{false, true} {
		create := (&dshandler{physicalInputMetadata: true}).CreateDevice
		if edge {
			create = (&dsedgehandler{physicalInputMetadata: true}).CreateDevice
		}
		dev, err := create(&device.CreateOptions{DeviceSpecific: `{"playbackDiagnostics":true}`})
		if err != nil {
			t.Fatal(err)
		}
		ds := dev.(*DualSense)
		defer releaseRearConverterTestIdentity(ds)
		ds.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
		pcm := make([]byte, USBHapticsAudioPacketSize)
		pcm[1], pcm[5] = 128, 64
		if !ds.HandleIsoOutTransfer(EndpointHapticsAudioOut, ds.IsoOutGeneration(EndpointHapticsAudioOut), pcm) {
			t.Fatal("USB refused")
		}
		m := ds.GetDeviceSpecificArgs()
		if m["hapticsConverter"] != legacyRearHapticsConverter || m["localMixedIO"] != nil || m["localMediaTiming"] != nil {
			t.Fatal("changed USB converter or framing")
		}
		if hostMediaClockAvailable() {
			rows := m["speakerUsbLevels"].([][6]uint64)
			if m["playbackDiagnostics"] != true || len(rows) != 1 || rows[0][4] != 32768 || rows[0][5] != 16384 {
				t.Fatal(rows)
			}
		}
	}
}

func TestUSBLevelsSplitByTimeAndGeneration(t *testing.T) {
	var levels usbLevels
	pcm := []byte{1, 0, 0, 128, 0, 0, 255, 127, 0xff}
	levels.observe(1, 1, pcm[:7])
	levels.observe(10, 1, pcm)
	levels.observe(250009, 1, make([]byte, 8))
	levels.observe(250010, 1, pcm[0:8])
	levels.observe(250011, 2, make([]byte, 8))
	r := levels.snapshot()
	if len(r) != 3 || r[0] != [6]uint64{10, 250009, 1, 2, 32768, 32767} ||
		r[1][3] != 1 || r[2] != [6]uint64{250011, 250011, 2, 1, 0, 0} {
		t.Fatal(r)
	}
	for i := uint64(3); i <= 150; i++ {
		levels.observe(i*250000, i, pcm)
	}
	r = levels.snapshot()
	if len(r) != 128 || r[0][2] != 23 || r[127][2] != 150 {
		t.Fatal(r)
	}
}

func TestSentLevelsExcludeHeaderAndPairSequence(t *testing.T) {
	var levels sentLevels
	b := make([]byte, 2+OutputStateV5Size+dualSenseV5SpeakerPayloadSize)
	b[16] = 255
	levels.observe(1, 1, b)
	binary.LittleEndian.PutUint16(b, OutputStateV5Size)
	levels.observe(1, 2, b[:len(b)-2])
	levels.observe(2, ^uint32(0), b)
	if r := levels.snapshot(); len(r) != 1 || r[0] != [3]uint64{2, 4294967295, 0} {
		t.Fatal(r)
	}
	b[len(b)-1] = 128
	for i := uint32(0); i < 100; i++ {
		levels.observe(uint64(i+5), i, b)
	}
	r := levels.snapshot()
	if len(r) != 64 || r[0] != [3]uint64{41, 36, 32768} || r[63] != [3]uint64{104, 99, 32768} {
		t.Fatal(r)
	}
}
