package api_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Alia5/VIIPER/device/dualsense"
	"github.com/Alia5/VIIPER/device/dualshock4"
	"github.com/Alia5/VIIPER/device/xbox360"
	"github.com/Alia5/VIIPER/internal/log"
	"github.com/Alia5/VIIPER/internal/server/api"
	"github.com/Alia5/VIIPER/internal/server/api/handler"
	srvusb "github.com/Alia5/VIIPER/internal/server/usb"
	"github.com/Alia5/VIIPER/usbip"
	"github.com/Alia5/VIIPER/viiperclient"
	"github.com/Alia5/VIIPER/virtualbus"
)

type captureDevice interface {
	SetInterfaceAltSetting(iface, alt uint8)
	ResetEndpoint(endpoint uint8)
	ResetMicrophonePCM()
	GetDeviceSpecificArgs() map[string]any
	HandleTransfer(context.Context, uint32, uint32, []byte) []byte
}

var captureAliases = []string{
	"dualshock4audioduplexv3events", "dualshock4audioonlyduplexv3events",
	dualsense.DeviceTypeCombinedAudioDuplexV5Events, dualsense.DeviceTypeCombinedAudioDuplexV5RawInputEvents,
	dualsense.DeviceTypeAudioOnlyDuplexV5Events, dualsense.DeviceTypeAudioOnlyDuplexV5RawInputEvents,
	dualsense.DeviceTypeEdgeCombinedAudioDuplexV5Events, dualsense.DeviceTypeEdgeCombinedAudioDuplexV5RawInputEvents,
}

func captureFrame(dev captureDevice, sequence uint32, marker byte) []byte {
	if _, ds4 := dev.(*dualshock4.DualShock4); ds4 {
		return makeDS4StreamFrame(sequence, bytes.Repeat([]byte{marker}, dualshock4.USBMicrophoneClientFrameSize))
	}
	return makeDualSenseStreamFrame(sequence, bytes.Repeat([]byte{marker}, dualsense.USBMicrophoneClientFrameSize))
}

func readCaptureEvent(t *testing.T, stream io.Reader, sequence uint32, active byte) uint64 {
	t.Helper()
	var frame [16 + 9]byte
	_, err := io.ReadFull(stream, frame[:])
	require.NoError(t, err)
	require.Equal(t, byte(0x85), frame[5])
	require.Equal(t, sequence, binary.LittleEndian.Uint32(frame[8:12]))
	require.Equal(t, active, frame[16])
	generation := binary.LittleEndian.Uint64(frame[17:])
	require.NotZero(t, generation)
	return generation
}

func requireCaptureMarker(t *testing.T, d captureDevice, marker byte) {
	t.Helper()
	packet := d.HandleTransfer(context.Background(), dualsense.EndpointMicrophoneIn&0x0F, usbip.DirIn, nil)
	require.NotEmpty(t, packet)
	require.Equal(t, bytes.Repeat([]byte{marker}, len(packet)), packet)
}

// Combined devices carry input and audio on the same stream. With a separate
// audio device, keep the Xbox controller connected across audio handoff.
func captureInputProbe(t *testing.T, client *viiperclient.Client, bus *virtualbus.VirtualBus,
	alias string, d captureDevice) func(*viiperclient.DeviceStream, uint32, bool) {
	t.Helper()
	if strings.Contains(alias, "audioonly") {
		stream, _, err := client.AddDeviceAndConnect(t.Context(), bus.BusID(), "xbox360", nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = stream.Close() })
		require.NoError(t, stream.SetWriteDeadline(time.Now().Add(6*time.Second)))
		var pad *xbox360.Xbox360
		for _, dev := range bus.Devices() {
			if x, ok := dev.(*xbox360.Xbox360); ok {
				pad = x
			}
		}
		require.NotNil(t, pad)
		return func(_ *viiperclient.DeviceStream, _ uint32, pressed bool) {
			t.Helper()
			var input xbox360.InputState
			if pressed {
				input.Buttons = xbox360.ButtonA
			}
			require.NoError(t, stream.WriteBinary(&input))
			var report [20]byte
			require.Eventually(t, func() bool {
				return pad.BuildInputReportInto(report[:]) == len(report) &&
					binary.LittleEndian.Uint16(report[2:4]) == uint16(input.Buttons)
			}, time.Second, time.Millisecond)
		}
	}
	return func(s *viiperclient.DeviceStream, seq uint32, pressed bool) {
		t.Helper()
		var frame []byte
		offset := 8
		if _, ds4 := d.(*dualshock4.DualShock4); ds4 {
			offset = 5
			state := dualshock4.NewInputState()
			if pressed {
				state.Buttons = dualshock4.ButtonSquare
			}
			payload, err := state.MarshalBinary()
			require.NoError(t, err)
			frame = loadStreamFrame(dualshock4.StreamFrameVersionV3, dualshock4.StreamFrameInputState, seq, payload)
		} else {
			state := dualsense.NewInputState()
			if pressed {
				state.Buttons = dualsense.ButtonSquare
			}
			var payload [dualsense.InputStateRawSize]byte
			require.NoError(t, state.MarshalRawInputInto(payload[:]))
			size := dualsense.InputStateSize
			if strings.Contains(alias, "rawinput") {
				size = dualsense.InputStateRawSize
			}
			frame = loadStreamFrame(dualsense.StreamFrameVersionV5, dualsense.StreamFrameInputState, seq, payload[:size])
		}
		_, err := s.Write(frame)
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		for {
			report := d.HandleTransfer(ctx, dualsense.EndpointIn, usbip.DirIn, nil)
			require.NoError(t, ctx.Err())
			if len(report) > offset && (report[offset]&byte(dualsense.ButtonSquare) != 0) == pressed {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
}

// A replacement API stream should observe the live state exactly once and
// inherit continuous capture. Only a true capture reset may discard that PCM.
func TestAPIServer_ActiveMicrophoneHandoff(t *testing.T) {
	usbServer := srvusb.New(srvusb.ServerConfig{Addr: "127.0.0.1:0"}, slog.Default(), log.NewRaw(nil))
	defer usbServer.Close() //nolint:errcheck
	server := api.New(usbServer, "127.0.0.1:0", api.ServerConfig{
		Addr: "127.0.0.1:0", DeviceHandlerConnectTimeout: 3 * time.Second,
	}, slog.Default())
	server.Router().Register("bus/{id}/add", handler.BusDeviceAdd(usbServer, server))
	server.Router().RegisterStream("bus/{busId}/{deviceid}", api.DeviceStreamHandler(usbServer))
	require.NoError(t, server.Start())
	defer server.Close()
	client := viiperclient.New(server.Addr())
	for index, alias := range captureAliases {
		t.Run(alias, func(t *testing.T) {
			busID := uint32(71100 + index)
			bus, err := virtualbus.NewWithBusID(busID)
			require.NoError(t, err)
			t.Cleanup(func() { _ = bus.Close() })
			require.NoError(t, usbServer.AddBus(bus))
			created, err := client.DeviceAdd(busID, alias, nil)
			require.NoError(t, err)
			require.Len(t, bus.Devices(), 1)
			d := bus.Devices()[0].(captureDevice)
			d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, 1)
			connect := func() (*viiperclient.DeviceStream, uint64) {
				s, err := client.OpenStream(t.Context(), busID, created.DevID)
				require.NoError(t, err)
				t.Cleanup(func() { _ = s.Close() })
				require.NoError(t, s.SetReadDeadline(time.Now().Add(3*time.Second)))
				require.NoError(t, s.SetWriteDeadline(time.Now().Add(3*time.Second)))
				return s, readCaptureEvent(t, s, 0, 1)
			}
			button := captureInputProbe(t, client, bus, alias, d)
			// Exercise both stream generations. Leave the events unread until
			// all controller transitions have reached the IN endpoint.
			const transitions = 16
			burst := func(s *viiperclient.DeviceStream, generation uint64, eventBase uint32) {
				t.Helper()
				for seq := range uint32(transitions) {
					active := byte(seq % 2)
					d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, active)
					button(s, seq, active == 0)
				}
				for seq := range uint32(transitions) {
					require.Equal(t, generation, readCaptureEvent(t, s, eventBase+seq, byte(seq%2)))
				}
			}
			prime := func(s *viiperclient.DeviceStream, marker byte) {
				for seq := range uint32(6) {
					_, err := s.Write(captureFrame(d, transitions+seq, marker))
					require.NoError(t, err)
				}
				require.Eventually(t, func() bool {
					return d.GetDeviceSpecificArgs()["microphoneQueuePrimed"] == true
				}, time.Second, time.Millisecond)
			}
			first, initial := connect()
			burst(first, initial, 1)
			prime(first, 0x22)
			// Keep first open until the coordinator transfers ownership.
			second, replacement := connect()
			require.Greater(t, replacement, initial)
			require.NoError(t, first.Close())
			requireCaptureMarker(t, d, 0x22)

			d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, 0)
			require.Equal(t, replacement, readCaptureEvent(t, second, 1, 0))
			require.Equal(t, 0, d.GetDeviceSpecificArgs()["queuedMicrophoneBytes"])
			requireCaptureMarker(t, d, 0)
			d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, 1)
			require.Equal(t, replacement, readCaptureEvent(t, second, 2, 1))
			burst(second, replacement, 3)
			prime(second, 0x55)
			requireCaptureMarker(t, d, 0x55)
		})
	}
}

type captureHeaderConn struct {
	net.Conn
	remaining chan struct{}
}

func (c *captureHeaderConn) Read(p []byte) (int, error) {
	if len(p) == dualsense.StreamFrameHeaderSize-1 {
		// Signal only once the first header byte has been consumed.
		close(c.remaining)
	}
	return c.Conn.Read(p)
}

func TestMicrophonePCMResetFencesFramedPayload(t *testing.T) {
	for _, alias := range captureAliases {
		t.Run(alias, func(t *testing.T) {
			reg := api.GetRegistration(alias)
			require.NotNil(t, reg)
			device, err := reg.CreateDevice(nil)
			require.NoError(t, err)
			d := device.(captureDevice)
			d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, 1)
			host, client := net.Pipe()
			defer host.Close()
			defer client.Close()
			require.NoError(t, client.SetDeadline(time.Now().Add(3*time.Second)))
			done := make(chan error, 1)
			conn := &captureHeaderConn{Conn: host, remaining: make(chan struct{})}
			go func() {
				done <- api.DeviceStreamHandler(nil)(conn, &device, slog.New(slog.NewTextHandler(io.Discard, nil)))
			}()

			generation := readCaptureEvent(t, client, 0, 1)
			var sequence uint32
			for i, boundary := range []string{"reopen", "endpoint", "disconnect", "partial header"} {
				// A split frame must still be validated and consume its
				// sequence, but never prime the next USB capture.
				frame := captureFrame(d, sequence, 0x11)
				sequence++
				split := len(frame) - 1
				if boundary == "partial header" {
					split = 1
				}
				_, err = client.Write(frame[:split])
				require.NoError(t, err)
				switch boundary {
				case "reopen":
					d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, 0)
					require.Equal(t, generation, readCaptureEvent(t, client, 1, 0))
					d.SetInterfaceAltSetting(dualsense.InterfaceMicrophone, 1)
					require.Equal(t, generation, readCaptureEvent(t, client, 2, 1))
				case "endpoint":
					d.ResetEndpoint(dualsense.EndpointMicrophoneIn)
				case "disconnect":
					d.ResetMicrophonePCM()
				case "partial header":
					select {
					case <-conn.remaining:
					case <-time.After(time.Second):
						t.Fatal("reader did not consume the first header byte")
					}
					d.ResetEndpoint(dualsense.EndpointMicrophoneIn)
				}
				require.Equal(t, 0, d.GetDeviceSpecificArgs()["queuedMicrophoneBytes"])
				_, err = client.Write(frame[split:])
				require.NoError(t, err)
				fresh := byte(0x44 + i)
				for range 6 {
					_, err = client.Write(captureFrame(d, sequence, fresh))
					require.NoError(t, err)
					sequence++
				}
				require.Eventually(t, func() bool {
					return d.GetDeviceSpecificArgs()["microphoneQueuePrimed"] == true
				}, time.Second, time.Millisecond, boundary)
				requireCaptureMarker(t, d, fresh)
			}
			require.NoError(t, client.Close())
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(3 * time.Second):
				t.Fatal("stream failed to release callbacks")
			}
		})
	}
}
