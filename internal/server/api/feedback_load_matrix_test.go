package api_test

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	viiperTesting "github.com/Alia5/VIIPER/_testing"
	"github.com/Alia5/VIIPER/device"
	"github.com/Alia5/VIIPER/device/dualsense"
	"github.com/Alia5/VIIPER/device/dualshock3"
	"github.com/Alia5/VIIPER/device/dualshock4"
	"github.com/Alia5/VIIPER/device/genericjoystick"
	"github.com/Alia5/VIIPER/device/ns2pro"
	"github.com/Alia5/VIIPER/device/xbox360"
	"github.com/Alia5/VIIPER/internal/server/api"
	"github.com/Alia5/VIIPER/usbip"
	"github.com/Alia5/VIIPER/virtualbus"
	"github.com/stretchr/testify/require"
)

type feedbackLoadConn struct {
	net.Conn
	armed   atomic.Bool
	blocked chan []byte
	resumed chan struct{}
}

func (c *feedbackLoadConn) Write(payload []byte) (int, error) {
	if c.armed.CompareAndSwap(true, false) {
		c.blocked <- append([]byte(nil), payload...)
		<-c.resumed
	}
	return c.Conn.Write(payload)
}

func loadStreamFrame(version, kind byte, sequence uint32, payload []byte) []byte {
	data := make([]byte, 16+len(payload))
	copy(data, "VPCM")
	data[4], data[5] = version, kind
	binary.LittleEndian.PutUint16(data[6:], uint16(len(payload)))
	binary.LittleEndian.PutUint32(data[8:], sequence)
	copy(data[16:], payload)
	crc := crc32.Update(0, crc32.IEEETable, data[4:12])
	binary.LittleEndian.PutUint32(data[12:], crc32.Update(crc, crc32.IEEETable, payload))
	return data
}

func TestFeedbackStallOutputMatrix(t *testing.T) {
	for _, kind := range []string{
		dualsense.DeviceTypeCombinedAudioDuplexV5RawInputEvents,
		dualsense.DeviceTypeGamepadOnlyV5RawInput,
		dualsense.DeviceTypeEdgeCombinedAudioDuplexV5RawInputEvents,
		dualsense.DeviceTypeEdgeGamepadOnlyV5RawInput,
		"dualshock4audioduplexv3", "dualshock4", "dualshock3", "xbox360", "ns2pro", "ns2gamecube", "genericjoystick",
	} {
		for _, delay := range []time.Duration{150 * time.Millisecond, 275 * time.Millisecond} {
			t.Run(fmt.Sprintf("%s/%s", kind, delay), func(t *testing.T) { runFeedbackLoadCase(t, kind, delay) })
		}
	}
}

func runFeedbackLoadCase(t *testing.T, kind string, delay time.Duration) {
	t.Helper()
	server := viiperTesting.NewTestServer(t).UsbServer
	defer server.Close()
	bus, err := virtualbus.NewWithBusID(83)
	require.NoError(t, err)
	defer bus.Close()
	require.NoError(t, server.AddBus(bus))
	registration := api.GetRegistration(kind)
	require.NotNil(t, registration)
	var options *device.CreateOptions
	if kind == "genericjoystick" {
		options = &device.CreateOptions{DeviceSpecific: `{"version":1,"registered":true,"buttonCount":16}`}
	}
	dev, err := registration.CreateDevice(options)
	require.NoError(t, err)
	_, err = bus.Add(dev)
	require.NoError(t, err)
	peer, loop := net.Pipe()
	stream := &feedbackLoadConn{Conn: loop, blocked: make(chan []byte, 1), resumed: make(chan struct{})}
	completed := make(chan error, 1)
	var resumeOnce sync.Once
	resume := func() { resumeOnce.Do(func() { close(stream.resumed) }) }
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	defer peer.Close()
	defer loop.Close()

	client := viiperTesting.NewUsbIpClient(t, server.Addr())
	devices, err := client.ListDevices()
	require.NoError(t, err)
	require.Len(t, devices, 1)
	attachment, err := client.AttachDevice(devices[0].BusID)
	require.NoError(t, err)
	host := attachment.Conn
	defer host.Close()
	setup := [8]byte{0, 9, 1}
	require.NoError(t, client.Submit(host, usbip.DirOut, 0, nil, &setup))
	if kind == "genericjoystick" {
		neutral := make([]byte, genericjoystick.ReportSize)
		genericjoystick.NewInputState().BuildReportInto(neutral)
		_, err = client.PollInputReport(host, neutral, viiperTesting.IntegrationTimeout)
		require.NoError(t, err)
	}
	go func() { completed <- registration.StreamHandler()(stream, &dev, logger) }()
	defer func() {
		resume()
		_ = peer.Close()
		_ = loop.Close()
		select {
		case <-completed:
		case <-time.After(time.Second):
			t.Error("stream did not finish")
		}
	}()
	go func() { _, _ = io.Copy(io.Discard, peer) }()

	var inEp, outEp uint32 = 1, 1
	var out []byte
	var input func(uint32, byte) []byte
	var marker func([]byte, byte) bool
	switch dev.(type) {
	case *dualsense.DualSense:
		inEp, outEp = 4, 3
		out = make([]byte, dualsense.OutputReportSize)
		out[0], out[1], out[3], out[4] = 2, 3, 51, 76
		input = func(seq uint32, value byte) []byte {
			state := dualsense.NewInputState()
			state.LX = int8(value)
			payload := make([]byte, dualsense.InputStateRawSize)
			require.NoError(t, state.MarshalRawInputInto(payload))
			return loadStreamFrame(dualsense.StreamFrameVersionV5, dualsense.StreamFrameInputState, seq, payload)
		}
		marker = func(report []byte, value byte) bool { return len(report) > 1 && report[1] == 128+value }
	case *dualshock4.DualShock4:
		inEp, outEp = 4, 3
		out = []byte{5, 7, 0, 0, 51, 76, 0, 0, 0, 0, 0}
		input = func(seq uint32, value byte) []byte {
			state := dualshock4.NewInputState()
			state.LX = int8(value)
			payload, err := state.MarshalBinary()
			require.NoError(t, err)
			if kind == "dualshock4" {
				return payload
			}
			return loadStreamFrame(dualshock4.StreamFrameVersionV3, dualshock4.StreamFrameInputState, seq, payload)
		}
		marker = func(report []byte, value byte) bool { return len(report) > 1 && report[1] == 128+value }
	case *dualshock3.DualShock3:
		outEp = 2
		out = []byte{1, 0, 0xff, 1, 0xff, 76}
		input = func(_ uint32, value byte) []byte {
			state := dualshock3.NeutralReport()
			state[6] = 128 + value
			return state[:]
		}
		marker = func(report []byte, value byte) bool { return len(report) > 6 && report[6] == 128+value }
	case *xbox360.Xbox360:
		out = []byte{0, 8, 0, 51, 76, 0, 0, 0}
		input = func(_ uint32, value byte) []byte {
			state := xbox360.InputState{LX: int16(value) * 100}
			b, err := state.MarshalBinary()
			require.NoError(t, err)
			return b
		}
		marker = func(report []byte, value byte) bool {
			return len(report) > 7 && binary.LittleEndian.Uint16(report[6:8]) == uint16(value)*100
		}
	case *ns2pro.NS2Pro:
		id := byte(ns2pro.ReportIDPro)
		out = make([]byte, ns2pro.OutputReportSize)
		out[0], out[1], out[17] = ns2pro.ReportIDOutput, 0x12, 0x34
		if kind == "ns2gamecube" {
			id = ns2pro.ReportIDGameCube
			out = []byte{3, 0x50, 1}
		}
		require.NoError(t, client.Submit(host, usbip.DirOut, 2, []byte{3, 0x91, 0, 0x0a, 0, 4, 0, 0, id, 0, 0, 0}, nil))
		require.NoError(t, client.Submit(host, usbip.DirOut, 2, []byte{3, 0x91, 0, 0x0d, 0, 8, 0, 0, 1, 0, 255, 255, 255, 255, 255, 255}, nil))
		input = func(_ uint32, value byte) []byte {
			state := ns2pro.InputState{LX: 2048 + uint16(value)}
			b, err := state.MarshalBinary()
			require.NoError(t, err)
			if kind == "ns2gamecube" {
				return append(b, 0, 0)
			}
			return b
		}
		marker = func(report []byte, value byte) bool {
			return len(report) > 7 && report[0] == id && report[6] == value && report[7]&15 == 8
		}
	case *genericjoystick.Joystick:
		input = func(_ uint32, value byte) []byte {
			state := genericjoystick.InputState{X: int16(value), Hat: 8}
			b, err := state.MarshalBinary()
			require.NoError(t, err)
			return b
		}
		marker = func(report []byte, value byte) bool {
			return len(report) > 2 && binary.LittleEndian.Uint16(report[1:3]) == 32767+uint16(value)
		}
	default:
		t.Fatalf("unmapped controller %T", dev)
	}

	write := func(seq uint32, value byte) { _, err := peer.Write(input(seq, value)); require.NoError(t, err) }
	read := func() (uint32, []byte) {
		t.Helper()
		var header [48]byte
		require.NoError(t, usbip.ReadExactly(host, header[:]))
		require.Equal(t, uint32(usbip.RetSubmitCode), binary.BigEndian.Uint32(header[:4]))
		require.Zero(t, int32(binary.BigEndian.Uint32(header[20:24])))
		seq := binary.BigEndian.Uint32(header[4:8])
		if seq == 700 {
			return seq, nil
		}
		result := make([]byte, binary.BigEndian.Uint32(header[24:28]))
		require.NoError(t, usbip.ReadExactly(host, result))
		return seq, result
	}
	submit := func(seq, dir, ep uint32, data []byte) {
		t.Helper()
		length := uint32(len(data))
		if dir == usbip.DirIn {
			length = 64
		}
		msg := usbip.CmdSubmit{Basic: usbip.HeaderBasic{Command: usbip.CmdSubmitCode, Seqnum: seq, Dir: dir, Ep: ep}, TransferBufferLen: length, NumberOfPackets: -1}
		require.NoError(t, msg.Write(host))
		if len(data) > 0 {
			_, err := host.Write(data)
			require.NoError(t, err)
		}
	}
	probe := func(firstSeq uint32, value byte) {
		t.Helper()
		for seq := firstSeq; seq < firstSeq+15; seq++ {
			submit(seq, usbip.DirIn, inEp, nil)
			got, result := read()
			if got == 700 {
				got, result = read()
			}
			require.Equal(t, seq, got)
			if marker(result, value) {
				return
			}
			t.Logf("waiting for input %d got %x", value, result)
		}
		t.Fatalf("could not read changed USB/IP input %d", value)
	}
	require.NoError(t, host.SetDeadline(time.Now().Add(4*time.Second)))
	require.NoError(t, peer.SetWriteDeadline(time.Now().Add(4*time.Second)))
	write(0, 20)
	if kind == "xbox360" || kind == "ns2pro" || kind == "ns2gamecube" {
		write(0, 20)
	}
	probe(100, 20)
	if out != nil {
		stream.armed.Store(true)
		submit(700, usbip.DirOut, outEp, out)
		select {
		case payload := <-stream.blocked:
			require.NotEmpty(t, payload)
		case <-time.After(time.Second):
			t.Fatal("host rumble never reached the broker's feedback writer")
		}
		time.AfterFunc(delay, resume)
	}
	write(1, 65)
	started := time.Now()
	probe(200, 65)
	t.Logf("changed input took %s during a %s feedback stall", time.Since(started), delay)
	if out != nil {
		select {
		case <-stream.resumed:
			t.Fatal("USB/IP input waited for feedback to unblock")
		default:
		}
		<-stream.resumed
	} else {
		time.Sleep(delay)
	}
	write(2, 96)
	probe(300, 96)
	require.Same(t, dev, bus.Devices()[0])
}
