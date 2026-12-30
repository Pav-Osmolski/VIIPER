package dualsense

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestLocalTimingCapability(t *testing.T) {
	for _, edge := range []bool{false, true} {
		for _, sony := range []bool{false, true} {
			d, _ := newRearIntegrationDevice(t, sony, edge)
			selected := d.GetDeviceSpecificArgs()["localMediaTiming"] == "media-qpc-v1"
			if (d.GetDeviceSpecificArgs()["localMixedIO"] == "media-qpc-mixed-v1") != selected {
				t.Fatal("mixed timing advertised without a compatible stream")
			}
			if (d.GetDeviceSpecificArgs()["localMediaIO"] == "media-qpc-io-v1") != selected {
				t.Fatal("detailed timing advertised without a compatible stream")
			}
			if selected != (sony && hostMediaClockAvailable()) {
				t.Fatalf("capability edge=%t sony=%t selected=%t", edge, sony, selected)
			}
		}
	}
}

func TestPlaybackRestartsDistinguishUSBResetsFromWriterLoss(t *testing.T) {
	// Two 10 ms USB blocks make two speaker packets. Restarting at that
	// boundary discards the partial second rear packet, even on a lossless
	// transport. A microphone reset alone must preserve both audio clocks.
	for _, edge := range []bool{false, true} {
		for _, mode := range []string{"continuous", "microphone", "pipe", "interface", "reselect"} {
			d, received := newRearIntegrationDevice(t, true, edge)
			packet := make([]byte, dualSenseV5SpeakerFrames*USBHapticsAudioFrameSize)
			const pairs = 16
			var starts, stops, resets uint64 = 1, 0, 0
			for i := range pairs {
				before := d.IsoOutGeneration(EndpointHapticsAudioOut)
				if i != 0 {
					switch mode {
					case "pipe":
						d.ResetEndpoint(EndpointHapticsAudioOut)
						resets++
					case "interface":
						d.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
						stops++
						d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
						starts++
					case "reselect":
						d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
						starts++
					case "microphone":
						d.ResetEndpoint(EndpointMicrophoneIn)
					}
				}
				current := d.IsoOutGeneration(EndpointHapticsAudioOut)
				if before != current && d.HandleIsoOutTransfer(EndpointHapticsAudioOut, before, packet) {
					t.Fatal("stale transfer crossed playback restart")
				}
				for range 2 {
					if !d.HandleIsoOutTransfer(EndpointHapticsAudioOut, current, packet) {
						t.Fatal("active transfer rejected")
					}
				}
			}
			wantRear := pairs
			if mode == "continuous" || mode == "microphone" {
				wantRear = (2*pairs*dualSenseV5SpeakerFrames - 19) / 512
			}
			if received.speakerPackets != pairs*2 || received.rearPackets != wantRear {
				t.Fatalf("edge=%t %s: front=%d rear=%d want %d/%d", edge, mode,
					received.speakerPackets, received.rearPackets, 2*pairs, wantRear)
			}
			snapshot := d.GetDeviceSpecificArgs()
			for k, want := range map[string]uint64{
				"speakerInterfaceStarts": starts, "speakerInterfaceStops": stops,
				"speakerPipeResets": resets, "speakerMediaGeneration": 1 + starts + stops + resets,
				"speakerTransfers": 2 * pairs, "speakerTransferBytes": uint64(2 * pairs * len(packet)),
				"mediaReportDrops": 0, "mediaReportBuildFailures": 0,
			} {
				if snapshot[k] != want {
					t.Fatalf("%s %s=%v want %d", mode, k, snapshot[k], want)
				}
			}
			t.Logf("edge=%t %s: %d front / %d rear", edge, mode, received.speakerPackets, received.rearPackets)
		}
	}
}

func TestCompletedMediaTimingBoundaries(t *testing.T) {
	if record := completedMediaTiming(0, 5, 5, 5); record[4] != 1 {
		t.Fatalf("lost successful instantaneous first write: %v", record)
	}
	for _, x := range [][3]uint64{{0, 1, 2}, {3, 2, 4}, {1, 3, 2}, {1, 1, 1 << 32}, {1, 1 << 32, 1 << 32}} {
		if completedMediaTiming(7, x[0], x[1], x[2]) != [12]byte{} {
			t.Fatalf("invalid timing accepted: %v", x)
		}
	}
}

func TestMixedWriteWindow(t *testing.T) {
	var c controlWriteWindow
	c.observe(0, 0, 12)
	c.observe(1, 30, 29)
	c.observe(2, 100, 101)
	c.observe(3, 120, 23120)
	c.observe(4, 23140, 23142)
	var record [controlWindowBytes]byte
	c.encode(record[:], 23160)
	if binary.LittleEndian.Uint32(record[:]) != 3 || binary.LittleEndian.Uint32(record[4:]) != 3 ||
		binary.LittleEndian.Uint32(record[8:]) != 23040 || binary.LittleEndian.Uint32(record[12:]) != 23000 {
		t.Fatalf("lost largest write in window: %v", record)
	}
	for _, stamp := range []uint64{20, 121, 1 << 32} {
		record[0] = 1
		c.encode(record[:], stamp)
		if record != [controlWindowBytes]byte{} {
			t.Fatalf("stale or invalid summary at %d", stamp)
		}
	}
}

func TestMixedWriterPreservesCommandsAndResetsWindow(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("requires Windows clock")
	}
	server, client := net.Pipe()
	w := newDualSenseOutputWriter(server, nil, nil)
	w.timedMedia, w.timedMediaIO, w.timedMixedIO = true, true, true
	go w.Run()
	defer w.Stop()
	defer client.Close()
	plain, _ := testV5Media(0x42)
	for i := range 2 {
		w.EnqueueControl(StreamFrameOutputState, plain)
		_, cmd := readDualSenseOutputFrame(t, client)
		if !bytes.Equal(cmd, plain) {
			t.Fatalf("command %d modified", i)
		}
	}
	for i := range 2 {
		w.EnqueueRealtimeHaptics(plain)
		h, packet := readDualSenseOutputFrame(t, client)
		if len(packet) != len(plain)+28+controlWindowBytes || !bytes.Equal(packet[:len(plain)], plain) ||
			binary.LittleEndian.Uint32(h[12:]) != framedStreamCRC(h[4:12], packet) {
			t.Fatal("incorrect media packet")
		}
		win := packet[len(packet)-controlWindowBytes:]
		if i == 0 && (binary.LittleEndian.Uint32(win) != 2 || binary.LittleEndian.Uint32(win[4:]) > 1) ||
			i == 1 && !bytes.Equal(win, make([]byte, controlWindowBytes)) {
			t.Fatalf("incorrect command window on packet %d: %v", i, win)
		}
	}
}

func TestDetailedTimingReportsPreviousWriteAcrossControlFrame(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("requires Windows clock")
	}
	server, client := net.Pipe()
	w := newDualSenseOutputWriter(server, nil, nil)
	w.timedMedia, w.timedMediaIO = true, true
	go w.Run()
	defer w.Stop()
	defer client.Close()
	plain, _ := testV5Media(0x42)
	w.EnqueueRealtimeHaptics(plain)
	_, first := readDualSenseOutputFrame(t, client)
	if len(first) != len(plain)+28 || !bytes.Equal(first[len(plain)+16:], make([]byte, 12)) {
		t.Fatal("first packet must have no preceding record")
	}
	w.EnqueueControl(StreamFrameOutputState, plain)
	_, cmd := readDualSenseOutputFrame(t, client)
	if !bytes.Equal(cmd, plain) {
		t.Fatal("command modified")
	}
	w.EnqueueRealtimeHaptics(plain)
	header, second := readDualSenseOutputFrame(t, client)
	if len(second) != len(plain)+28 || !bytes.Equal(second[:len(plain)], plain) ||
		binary.LittleEndian.Uint32(header[12:]) != framedStreamCRC(header[4:12], second) {
		t.Fatal("payload or checksum changed")
	}
	prev := second[len(plain)+16:]
	if binary.LittleEndian.Uint32(prev) != 0 || binary.LittleEndian.Uint32(prev[4:]) == 0 {
		t.Fatalf("expected timing for sequence zero across control frame, got %v", prev)
	}
}

func TestTimedWriterPreservesMediaAndCommands(t *testing.T) {
	if !hostMediaClockAvailable() {
		t.Skip("requires Windows host timestamps")
	}
	server, client := net.Pipe()
	w := newDualSenseOutputWriter(server, nil, nil)
	w.timedMedia = true
	go w.Run()
	defer w.Stop()
	defer client.Close()
	want, pcm := testV5Media(0x41)
	for n, kind := range []byte{StreamFrameTimedRealtimeHaptics, StreamFrameTimedAudioHaptics, StreamFrameOutputState} {
		plain := want
		switch kind {
		case StreamFrameTimedRealtimeHaptics:
			w.EnqueueRealtimeHaptics(want)
		case StreamFrameTimedAudioHaptics:
			w.EnqueueAtomicAudioHaptics(want, pcm)
			plain = binary.LittleEndian.AppendUint16(nil, uint16(len(want)))
			plain = append(append(plain, want...), pcm...)
		default:
			w.EnqueueControl(kind, want)
		}
		header, body := readDualSenseOutputFrame(t, client)
		if header[5] != kind || binary.LittleEndian.Uint32(header[8:]) != uint32(n) ||
			binary.LittleEndian.Uint32(header[12:]) != framedStreamCRC(header[4:12], body) {
			t.Fatalf("bad kind, sequence or CRC: % x", header)
		}
		if kind != StreamFrameOutputState {
			if len(body) != len(plain)+16 {
				t.Fatal("trailer size")
			}
			when := body[len(plain):]
			queued := binary.LittleEndian.Uint64(when)
			if queued == 0 || binary.LittleEndian.Uint64(when[8:]) < queued {
				t.Fatalf("invalid times % x", when)
			}
			body = body[:len(plain)]
		}
		if !bytes.Equal(body, plain) {
			t.Fatalf("payload changed for %#x", kind)
		}
	}
}

type timingDiscardConn struct{ net.Conn }

func (timingDiscardConn) Write(p []byte) (int, error) { return len(p), nil }

// Isolate the timestamp and framing cost from socket I/O and scheduling.
func BenchmarkLocalMediaFraming(b *testing.B) {
	for _, mode := range []string{"standard", "timed"} {
		b.Run(mode, func(b *testing.B) {
			w := newDualSenseOutputWriter(timingDiscardConn{}, nil, nil)
			w.timedMedia = mode == "timed"
			if w.timedMedia && !hostMediaClockAvailable() {
				b.Skip("Windows only")
			}
			frame := dualSenseOutputFrame{frameType: StreamFrameRealtimeHaptics, payload: make([]byte, OutputStateV5Size)}
			b.ReportAllocs()
			for b.Loop() {
				w.markMedia(&frame)
				if !w.write(frame) {
					b.Fatal("write")
				}
			}
		})
	}
}
