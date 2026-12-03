package dualshock3_test

import (
	"context"
	"io"
	"testing"
	"time"

	viiperTesting "github.com/Alia5/VIIPER/_testing"
	"github.com/Alia5/VIIPER/device/dualshock3"
	_ "github.com/Alia5/VIIPER/internal/devicecatalog"
	"github.com/Alia5/VIIPER/internal/server/api"
	"github.com/Alia5/VIIPER/internal/server/api/handler"
	"github.com/Alia5/VIIPER/usbip"
	"github.com/Alia5/VIIPER/viiperclient"
	"github.com/Alia5/VIIPER/virtualbus"
)

func TestVirtualDualShock3ViaLocalUSBIP(t *testing.T) {
	s := viiperTesting.NewTestServer(t)
	t.Cleanup(func() { s.UsbServer.Close() })
	t.Cleanup(func() { s.ApiServer.Close() })
	router := s.ApiServer.Router()
	router.Register("bus/{id}/add", handler.BusDeviceAdd(s.UsbServer, s.ApiServer))
	router.RegisterStream("bus/{busId}/{deviceid}", api.DeviceStreamHandler(s.UsbServer))
	if err := s.ApiServer.Start(); err != nil {
		t.Fatal(err)
	}
	bus, err := virtualbus.NewWithBusID(1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bus.Close() })
	s.UsbServer.AddBus(bus)
	client := viiperclient.New(s.ApiServer.Addr())
	created, err := client.DeviceAddCtx(context.Background(), bus.BusID(), "dualshock3", nil)
	if err != nil || created.Type != "dualshock3" {
		t.Fatalf("create device: %+v, %v", created, err)
	}

	host := viiperTesting.NewUsbIpClient(t, s.UsbServer.Addr())
	devices, err := host.ListDevices()
	if err != nil || len(devices) != 1 {
		t.Fatalf("list device: %+v, %v", devices, err)
	}
	if devices[0].IDVendor != 0x054c || devices[0].IDProduct != 0x0268 {
		t.Fatalf("unexpected USB identity: %04x:%04x", devices[0].IDVendor, devices[0].IDProduct)
	}
	imported, err := host.AttachDevice(devices[0].BusID)
	if err != nil {
		t.Fatal(err)
	}
	defer imported.Conn.Close()

	configure := [8]byte{0, 9, 1}
	if err := host.Submit(imported.Conn, usbip.DirOut, 0, nil, &configure); err != nil {
		t.Fatal(err)
	}
	neutral := dualshock3.NeutralReport()
	if _, err := host.PollInputReport(imported.Conn, neutral[:], viiperTesting.IntegrationTimeout); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := client.OpenStream(ctx, bus.BusID(), created.DevID)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	feedback := make(chan [2]byte, 2)
	errs := make(chan error, 1)
	go func() {
		for range 2 {
			var motors [2]byte
			if _, err := io.ReadFull(stream, motors[:]); err != nil {
				errs <- err
				return
			}
			feedback <- motors
		}
	}()
	for _, pressure := range []byte{77, 179, 128, 0} {
		report := neutral
		if pressure != 0 {
			report[3] = 0x40
		}
		report[24] = pressure
		if _, err := stream.Write(report[:]); err != nil {
			t.Fatal(err)
		}
		if _, err := host.PollInputReport(imported.Conn, report[:], viiperTesting.IntegrationTimeout); err != nil {
			t.Fatalf("pressure %d: %v", pressure, err)
		}
	}

	output := make([]byte, dualshock3.OutputSize)
	output[0], output[2], output[3], output[4], output[5] = 1, 255, 1, 255, 90
	if err := host.Submit(imported.Conn, usbip.DirOut, 2, output, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range [][2]byte{{0, 0}, {90, 255}} {
		select {
		case got := <-feedback:
			if got != want {
				t.Fatalf("feedback = %v, want %v", got, want)
			}
		case err := <-errs:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
