package dualshock3

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/Alia5/VIIPER/usb"
	"github.com/Alia5/VIIPER/usbip"
)

func TestPressureAcrossInterruptAndWindowsFeatureReports(t *testing.T) {
	d, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.GetDescriptor().Device; got.IDVendor != 0x054c || got.IDProduct != 0x0268 {
		t.Fatalf("incorrect USB identity: %#v", got)
	}
	if _, err := d.GetDescriptor().Interfaces[0].HID.ReportDescriptor.Bytes(); err != nil {
		t.Fatal(err)
	}
	producer := d.acquireProducer()
	if d.acquireProducer() != nil {
		t.Fatal("a second producer was accepted")
	}
	report := NeutralReport()
	report[3] = 0x40
	report[24] = 77
	if err := d.publish(producer, report); err != nil {
		t.Fatal(err)
	}
	interrupt := d.HandleTransfer(context.Background(), 1, usbip.DirIn, nil)
	if !bytes.Equal(interrupt, report[:]) {
		t.Fatalf("interrupt report lost pressure: %v", interrupt)
	}
	feature, accepted := d.HandleControl(0xa1, 1, 0x03f2, 0, 64, nil)
	if !accepted || len(feature) != 50 || feature[0] != 0xf2 || !bytes.Equal(feature[1:], report[:]) {
		t.Fatalf("incorrect Windows feature report: %v", feature)
	}
	probe, accepted := d.HandleControl(0xa1, 1, 0x03f2, 0, 17, nil)
	if !accepted || len(probe) != 17 || !bytes.Equal(probe[4:10], d.address[:]) {
		t.Fatalf("incorrect identity probe: %v", probe)
	}
	d.releaseProducer(producer)
	if actual := d.inputReport(); actual != NeutralReport() {
		t.Fatalf("producer disconnect did not clear input: %v", actual)
	}
	if err := d.publish(producer, report); err == nil {
		t.Fatal("stale producer could publish")
	}
}

func TestReportAndRumbleThroughManagementStream(t *testing.T) {
	d, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var dev usb.Device = d
	client, server := net.Pipe()
	defer server.Close()
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- (handler{}).StreamHandler()(server, &dev, slog.Default())
	}()
	var feedback [2]byte
	if _, err := io.ReadFull(client, feedback[:]); err != nil || feedback != [2]byte{} {
		t.Fatalf("bad initial feedback: %v, %v", feedback, err)
	}
	report := NeutralReport()
	report[2], report[14] = 0x10, 183
	if _, err := client.Write(report[:21]); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(report[21:]); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for d.inputReport() != report {
		if !time.Now().Before(deadline) {
			t.Fatal("fragmented input report was not published")
		}
		time.Sleep(time.Millisecond)
	}
	d.HandleTransfer(context.Background(), 2, usbip.DirOut, []byte{1, 0, 0xff, 1, 0xff, 125})
	if _, err := io.ReadFull(client, feedback[:]); err != nil || feedback != [2]byte{125, 255} {
		t.Fatalf("bad motor feedback: %v, %v", feedback, err)
	}
	_ = client.Close()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("management stream did not close")
	}
	if d.inputReport() != NeutralReport() {
		t.Fatal("management stream ended without a neutral input report")
	}
}
