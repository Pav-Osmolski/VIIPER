package dualsense

import (
	"bytes"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Alia5/VIIPER/device"
)

// During a 76.702 ms Bluetooth submission gap in issue #164 the receiver
// still read eight front, eight rear and fifteen control packets. Compare
// that case with a reader that stops draining the mixed stream for the same
// interval. Both are below the media recovery threshold.
func TestMixedWriterDistinguishesDownstreamGapFromBlockedStream(t *testing.T) {
	for _, tc := range []struct {
		name      string
		readDelay time.Duration
	}{
		{"downstream-only", 0},
		{"blocked-stream", 76_702 * time.Microsecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server, client := net.Pipe()
				defer client.Close()
				w := newDualSenseOutputWriter(server, nil, nil)
				w.timedMedia, w.timedMediaIO, w.timedMixedIO = true, true, true
				go w.Run()
				defer w.Stop()
				if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}

				// Generate media every 10 ms and controls every 5 ms even
				// when the first net.Pipe write is blocked by the reader.
				go func() {
					for i := range 15 {
						if i > 0 {
							time.Sleep(5 * time.Millisecond)
						}
						feedback, pcm := testV5Media(byte(i))
						if i%2 == 0 {
							w.EnqueueRealtimeHaptics(feedback)
							w.EnqueueAtomicAudioHaptics(feedback, pcm)
						}
						w.EnqueueControl(StreamFrameOutputState, feedback)
					}
				}()

				time.Sleep(tc.readDelay)
				var rear, front, controls int
				for range 8 + 8 + 15 {
					h, body := readDualSenseOutputFrame(t, client)
					switch h[5] {
					case StreamFrameTimedRealtimeHaptics, StreamFrameRealtimeHaptics:
						rear++
					case StreamFrameTimedAudioHaptics, StreamFrameAtomicAudioHaptics:
						front++
					case StreamFrameOutputState:
						if body[0] != byte(controls) {
							t.Fatalf("command %d arrived out of order", controls)
						}
						controls++
					default:
						t.Fatalf("unexpected frame type %#x", h[5])
					}
				}

				if rear != 8 || front != 8 || controls != 15 {
					t.Fatalf("received rear=%d front=%d controls=%d", rear, front, controls)
				}

				// synctest controls Go's writer clock, not the Windows QPC
				// embedded in the frame. Inspect cumulative diagnostics here.
				synctest.Wait()
				wantMax := uint64(tc.readDelay.Microseconds())
				snapshot := map[string]any{}
				w.telemetry.pressure.describe(snapshot)
				if got := snapshot["speakerMaxWriteUS"]; got != wantMax {
					t.Fatalf("speakerMaxWriteUS=%v, want %d", got, wantMax)
				}
				for _, key := range []string{"speakerWriterStalls", "speakerExpiredMedia", "speakerRecoveryRetired"} {
					if got := snapshot[key]; got != uint64(0) {
						t.Fatalf("%s=%v, want 0", key, got)
					}
				}
			})
		})
	}
}

func TestPlaybackHistoryWrapAndTransferBoundaries(t *testing.T) {
	var h playbackHistory
	for i := range uint64(73) {
		h.record(1000+i, playbackGap, 9, 50000)
	}
	events := h.snapshot()
	if len(events) != 64 || events[0][0] != 1009 || events[63][0] != 1072 {
		t.Fatal("incorrect ring order")
	}
	if !hostMediaClockAvailable() {
		t.Skip("requires QPC")
	}
	for _, edge := range []bool{false, true} {
		d, _ := newRearIntegrationDevice(t, true, edge)
		packet := make([]byte, dualSenseV5SpeakerFrames*USBHapticsAudioFrameSize)
		play := func() {
			if !d.HandleIsoOutTransfer(EndpointHapticsAudioOut, d.IsoOutGeneration(EndpointHapticsAudioOut), packet) {
				t.Fatal("transfer rejected")
			}
		}
		play()
		d.mediaMu.Lock()
		d.playbackHistory.lastTransfer = time.Now().Add(-80 * time.Millisecond)
		d.mediaMu.Unlock()
		play()
		d.ResetEndpoint(EndpointMicrophoneIn)
		d.ResetEndpoint(EndpointHapticsAudioOut)
		play()
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 0)
		d.SetInterfaceAltSetting(InterfaceHapticsAudio, 1)
		play()
		got := d.GetDeviceSpecificArgs()["speakerEvents"].([][4]uint64)
		want := []uint64{playbackStart, playbackFirst, playbackGap, playbackPipeReset, playbackFirst, playbackStop, playbackStart, playbackFirst}
		if len(got) != len(want) {
			t.Fatalf("edge=%v events=%v", edge, got)
		}
		for i, event := range got {
			if event[1] != want[i] || event[0] == 0 || (i > 0 && event[0] < got[i-1][0]) {
				t.Fatalf("edge=%v event %d: %v", edge, i, event)
			}
		}
		if got[2][3] < 80000 || got[3][2] == got[2][2] || got[4][2] != got[3][2] {
			t.Fatal("incorrect gap or reset generation")
		}
	}
}

func TestMixedWriterRecoveryKeepsFreshMediaAndOrderedControls(t *testing.T) {
	for _, mode := range []string{"mixed", "preserve", "old-client", "no-stall", "failed"} {
		server, client := net.Pipe()
		w := newDualSenseOutputWriter(server, nil, nil)
		w.timedMixedIO = mode != "old-client"
		w.preserveQueuedMedia = mode == "preserve"
		end := time.Now()
		stall := device.StreamMediaMaximumQueueAge
		if mode == "no-stall" {
			stall -= time.Microsecond
		}
		w.observeMixedWrite(end.Add(-stall), end, mode != "failed")
		if (mode == "mixed") != (!w.recoverAfter.IsZero()) {
			t.Fatalf("wrong recovery mode %s", mode)
		}
		if mode != "mixed" {
			client.Close()
			server.Close()
			continue
		}
		// A backlogged front and rear frame that would normally still be live.
		old, pcm := testV5Media(1)
		w.EnqueueAtomicAudioHaptics(old, pcm)
		w.EnqueueRealtimeHaptics(old)
		for _, frame := range []dualSenseOutputFrame{<-w.audio, <-w.realtimeHaptics} {
			frame.queuedAt = end.Add(-50 * time.Millisecond)
			if !w.writeAndRelease(frame) {
				t.Fatal("stream failed during recovery")
			}
		}
		if w.telemetry.pressure.catchup.Load()+w.telemetry.pressure.expired.Load() != 2 ||
			w.telemetry.droppedPayloads.Load() != 1 || len(w.audioFree) != cap(w.audioFree) || len(w.realtimeFree) != cap(w.realtimeFree) {
			t.Fatal("retired frames or pool ownership incorrect")
		}
		if err := client.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		go w.Run()
		w.EnqueueControl(StreamFrameOutputState, old)
		_, read := readDualSenseOutputFrame(t, client)
		if !bytes.Equal(read, old) {
			t.Fatal("control changed")
		}
		fresh, pcm := testV5Media(2)
		w.EnqueueRealtimeHaptics(fresh)
		_, read = readDualSenseOutputFrame(t, client)
		if !bytes.Equal(fresh, read) {
			t.Fatal("lost fresh rear data")
		}
		w.EnqueueAtomicAudioHaptics(fresh, pcm)
		_, read = readDualSenseOutputFrame(t, client)
		if !bytes.Equal(read[2:2+len(fresh)], fresh) || !bytes.Equal(read[2+len(fresh):], pcm) {
			t.Fatal("lost fresh front data")
		}
		w.Stop()
		client.Close()
	}
}

func TestNativePressureRejectsOnlyExcessAndReportsIt(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	w := newDualSenseOutputWriter(server, nil, nil)
	var state OutputState
	state.RawOutputReport[0] = ReportIDOutput
	for i := 0; i < cap(w.control); i++ {
		state.RawOutputReport[11] = byte(i)
		if !w.EnqueueOutputState(state) {
			t.Fatal("early rejection")
		}
	}
	if w.EnqueueOutputState(state) {
		t.Fatal("accepted excess")
	}
	if w.telemetry.pressure.controlRejected.Load() != 1 || w.telemetry.pressure.controlHigh.Load() != uint64(cap(w.control)) {
		t.Fatal("incorrect pressure counters")
	}
	w.drainOrderedControl()
	if !w.EnqueueOutputState(state) {
		t.Fatal("failed to recover")
	}
	w.drainOrderedControl()
}
