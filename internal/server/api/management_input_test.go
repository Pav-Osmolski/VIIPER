package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Alia5/VIIPER/device/dualshock4"
	"github.com/Alia5/VIIPER/internal/log"
	"github.com/Alia5/VIIPER/internal/server/api"
	"github.com/Alia5/VIIPER/internal/server/api/auth"
	"github.com/Alia5/VIIPER/internal/server/api/handler"
	srvusb "github.com/Alia5/VIIPER/internal/server/usb"
	"github.com/Alia5/VIIPER/usbip"
	"github.com/Alia5/VIIPER/viiperclient"
	"github.com/Alia5/VIIPER/virtualbus"
)

func TestDS4InputDuringAuthenticatedStatus(t *testing.T) {
	probe := newDS4StatusProbe(t)
	var worst time.Duration
	for range 8 {
		worst = max(worst, probe())
	}
	t.Logf("Longest HID IN gap during authenticated status requests: %s", worst)
}

// One operation opens a fresh management connection while the authenticated
// DS4 stream alternates press/release. Run with -cpu=1 to stress contention.
// Only delivery and ordering gate CI. Timing depends on the host and scheduler.
func BenchmarkDS4InputDuringAuthenticatedStatus(b *testing.B) {
	probe := newDS4StatusProbe(b)
	var worst, sum time.Duration
	for b.Loop() {
		gap := probe()
		worst = max(worst, gap)
		sum += gap
	}
	b.ReportMetric(float64(sum)/float64(b.N)/float64(time.Microsecond), "mean-peak-us")
	b.ReportMetric(float64(worst)/float64(time.Microsecond), "max-gap-us")
}

func newDS4StatusProbe(t testing.TB) func() time.Duration {
	const addr, password = "127.0.0.1:0", "ds4-test-only"
	logger := slog.New(slog.DiscardHandler)
	usb := srvusb.New(srvusb.ServerConfig{Addr: addr}, logger, log.NewRaw(nil))
	t.Cleanup(func() { _ = usb.Close() })
	bus, err := virtualbus.NewWithBusID(71008)
	require.NoError(t, err)
	t.Cleanup(func() { _ = bus.Close() })
	require.NoError(t, usb.AddBus(bus))

	server := api.New(usb, addr, api.ServerConfig{
		Addr: addr, RequireLocalHostAuth: true, Password: password,
		DeviceHandlerConnectTimeout: 5 * time.Second,
	}, logger)
	server.Router().Register("bus/{id}/add", handler.BusDeviceAdd(usb, server))
	server.Router().RegisterStream("bus/{busId}/{deviceid}", api.DeviceStreamHandler(usb))
	server.Router().Register("bus/{busId}/{devId}/microphone-interface", handler.BusDeviceMicrophoneInterfaceStatus(usb))
	require.NoError(t, server.Start())
	t.Cleanup(server.Close)

	address := server.Addr()
	client := viiperclient.NewWithPassword(address, password)
	stream, device, err := client.AddDeviceAndConnect(t.Context(), bus.BusID(), "dualshock4audioduplexv3", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	ds4 := bus.Devices()[0].(*dualshock4.DualShock4)
	ds4.SetInterfaceAltSetting(dualshock4.InterfaceMicrophone, 1)
	path := fmt.Sprintf("bus/%d/%s/microphone-interface\x00", bus.BusID(), device.DevID)
	// Isolate the server cost. The Go client runs in the same process here.
	key, err := auth.DeriveKey(password)
	require.NoError(t, err)

	var seq uint32
	state := dualshock4.NewInputState()
	next := func(ctx context.Context) time.Time {
		state.Buttons ^= dualshock4.ButtonSquare
		payload, err := state.MarshalBinary()
		require.NoError(t, err)
		frame := loadStreamFrame(dualshock4.StreamFrameVersionV3, dualshock4.StreamFrameInputState, seq, payload)
		seq++
		_, err = stream.Write(frame)
		require.NoError(t, err)
		// Read the real HID endpoint directly. No imported USB device or driver.
		for {
			report := ds4.HandleTransfer(ctx, dualshock4.EndpointIn, usbip.DirIn, nil)
			now := time.Now()
			require.NoError(t, ctx.Err())
			require.Len(t, report, dualshock4.InputReportSize)
			if seq == 1 && report[5]&byte(dualshock4.ButtonSquare) == 0 {
				continue // Stream ownership publishes an initial neutral report.
			}
			require.Equal(t, byte(state.Buttons), report[5]&byte(dualshock4.ButtonSquare))
			return now
		}
	}
	return func() time.Duration {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		deadline, _ := ctx.Deadline()
		require.NoError(t, stream.SetWriteDeadline(deadline))
		done := make(chan error, 1)
		previous := next(ctx) // Begin each request after a confirmed press.
		go func() { done <- readActiveMicrophone(address, path, key) }()
		var worst time.Duration
		for {
			now := next(ctx)
			worst = max(worst, now.Sub(previous))
			previous = now
			if state.Buttons != 0 {
				continue // Finish with the release even if the request is done.
			}
			select {
			case err := <-done:
				require.NoError(t, err)
				return worst
			default:
			}
		}
	}
}

func readActiveMicrophone(addr, path string, key []byte) error {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	client, server, err := auth.HandleAuthHandshake(bufio.NewReader(conn), conn, key, true)
	if err != nil {
		return err
	}
	secure, err := auth.WrapConn(conn, auth.DeriveSessionKey(key, server, client), auth.Client)
	if err != nil {
		return err
	}
	if _, err := secure.Write([]byte(path)); err != nil {
		return err
	}
	var status struct{ Active bool }
	if err := json.NewDecoder(secure).Decode(&status); err != nil {
		return err
	}
	if !status.Active {
		return fmt.Errorf("missing active microphone in DS4 status")
	}
	return nil
}
