package dualshock4

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/Alia5/VIIPER/internal/server/api"
	"github.com/Alia5/VIIPER/usbip"
	"github.com/stretchr/testify/require"
)

// Use the production stream dispatcher. It sees the concrete DualShock4 type,
// so dispatching directly through the create alias would mask lost negotiation.
func TestDualShock4MicrophoneEventNegotiation(t *testing.T) {
	for _, tc := range []struct {
		alias      string
		interfaces uint8
		events     bool
	}{
		{"dualshock4audioduplexv3", 4, false},
		{"dualshock4audioonlyduplexv3", 3, false},
		{"dualshock4audioduplexv3events", 4, true},
		{"dualshock4audioonlyduplexv3events", 3, true},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			reg := api.GetRegistration(tc.alias)
			require.NotNil(t, reg)
			dev, err := reg.CreateDevice(nil)
			require.NoError(t, err)
			d := dev.(*DualShock4)
			require.Equal(t, tc.interfaces, d.GetDescriptor().NumInterfaces())
			d.SetInterfaceAltSetting(InterfaceSpeaker, 1)

			// Disconnect with capture active, then reattach and close capture.
			for stream := uint64(1); stream <= 2; stream++ {
				host, client := net.Pipe()
				defer client.Close()
				require.NoError(t, client.SetDeadline(time.Now().Add(3*time.Second)))
				done := make(chan error, 1)
				go func() {
					done <- api.DeviceStreamHandler(nil)(host, &dev, slog.New(slog.NewTextHandler(io.Discard, nil)))
				}()
				// A synchronous pipe write proves the framed reader is attached
				// without relying on a timeout to test legacy event suppression.
				_, err := client.Write(makeDualShock4StreamFrame(StreamFrameInputState, 0, make([]byte, InputStateSize)))
				require.NoError(t, err)
				var sequence uint32
				if tc.events {
					requireDS4Frame(t, client, 0x85, sequence, capturePayload(byte(stream-1), stream))
					sequence++
				}

				active := byte(2 - stream)
				d.SetInterfaceAltSetting(InterfaceMicrophone, active)
				d.SetInterfaceAltSetting(InterfaceMicrophone, active)
				d.ResetEndpoint(EndpointMicrophoneIn)
				if tc.events {
					requireDS4Frame(t, client, 0x85, sequence, capturePayload(active, stream))
					sequence++
				}
				// An unchanged alt setting or endpoint reset must not produce
				// a second notification or consume a sequence number.
				pcm := []byte{1, 2, 3, 4}
				d.HandleTransfer(context.Background(), EndpointAudioOut, usbip.DirOut, pcm)
				requireDS4Frame(t, client, StreamFrameSpeakerPCM, sequence, pcm)
				require.NoError(t, client.Close())
				select {
				case err := <-done:
					require.NoError(t, err)
				case <-time.After(3 * time.Second):
					t.Fatal("stream failed to release callbacks")
				}
				require.Nil(t, d.microphoneInterfaceStateFunc)
			}
		})
	}
}

func TestDualShock4MicrophoneEventsUnderBackpressure(t *testing.T) {
	host, client := net.Pipe()
	defer client.Close()
	defer host.Close()
	require.NoError(t, client.SetReadDeadline(time.Now().Add(3*time.Second)))
	w := newDualShock4OutputWriter(host, StreamFrameVersionV3)
	w.microphone = &dualShock4MicrophoneEvents{}
	const generation = 0x123456789ABCDEF0

	// Saturate both queues without a socket consumer. A capture transition
	// cannot displace the last motor stop, or vice versa.
	for n := 1; n < dualShock4ControlCapacity; n++ {
		require.True(t, w.EnqueueControl(StreamFrameOutputState, []byte{byte(n), 0, 0, 0, 0, 0, 0}))
	}
	capacity := len(w.microphone.queue)
	for n := 0; n <= capacity*2; n++ {
		w.enqueueMicrophoneInterfaceState(n%2 != 0, generation)
	}
	require.True(t, w.EnqueueControl(StreamFrameOutputState, make([]byte, 7)))
	w.ResetSpeaker()
	go w.Run()
	defer w.Stop()

	var sequence uint32
	for n := 0; n < capacity; n++ {
		if n < dualShock4ControlCapacity {
			motor := byte((n + 1) % dualShock4ControlCapacity)
			requireDS4Frame(t, client, StreamFrameOutputState, sequence, []byte{motor, 0, 0, 0, 0, 0, 0})
			sequence++
		}
		active := byte(n % 2)
		if n == capacity-1 {
			active = 0 // The latest closed state replaced the stale open tail.
		}
		requireDS4Frame(t, client, 0x85, sequence, capturePayload(active, generation))
		sequence++
	}
	w.enqueueMicrophoneInterfaceState(true, generation)
	requireDS4Frame(t, client, 0x85, sequence, capturePayload(1, generation))
}

func capturePayload(active byte, generation uint64) []byte {
	return binary.LittleEndian.AppendUint64([]byte{active}, generation)
}

func requireDS4Frame(t *testing.T, r io.Reader, kind byte, sequence uint32, payload []byte) {
	t.Helper()
	expected := makeDualShock4StreamFrame(kind, sequence, payload)
	got := make([]byte, len(expected))
	_, err := io.ReadFull(r, got)
	require.NoError(t, err)
	require.Equal(t, expected, got)
}
