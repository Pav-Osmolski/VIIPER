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
			if (d.GetDeviceSpecificArgs()["localMediaIO"] == "media-qpc-io-v1") != selected {
				t.Fatal("detailed timing advertised without a compatible stream")
			}
			if selected != (sony && hostMediaClockAvailable()) {
				t.Fatalf("capability edge=%t sony=%t selected=%t", edge, sony, selected)
			}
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
