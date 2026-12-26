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
			if selected != (sony && hostMediaClockAvailable()) {
				t.Fatalf("capability edge=%t sony=%t selected=%t", edge, sony, selected)
			}
		}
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
