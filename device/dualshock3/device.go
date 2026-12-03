// Package dualshock3 exposes a USB DualShock 3-compatible controller.
package dualshock3

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/Alia5/VIIPER/device"
	"github.com/Alia5/VIIPER/usb"
	"github.com/Alia5/VIIPER/usb/hid"
	"github.com/Alia5/VIIPER/usbip"
)

const (
	InputSize       = 49
	OutputSize      = 49
	inputID         = 1
	featureIdentity = 0xf2
	featureHost     = 0xf5
)

type Report [InputSize]byte

func NeutralReport() Report {
	var report Report
	report[0] = inputID
	for i := 6; i < 10; i++ {
		report[i] = 128
	}
	report[29], report[30], report[31] = 2, 5, 0x10
	for i := 41; i < InputSize; i += 2 {
		binary.BigEndian.PutUint16(report[i:], 512)
	}
	report[45] = 2
	report[46] = 113
	return report
}

type DualShock3 struct {
	mu         sync.Mutex
	report     Report
	descriptor usb.Descriptor
	address    [6]byte
	producer   chan [2]byte
	motors     [2]byte
	timers     [2]*time.Timer
	revision   [2]uint64
}

func New(options *device.CreateOptions) (*DualShock3, error) {
	if options != nil && (options.IDVendor != nil || options.IDProduct != nil) {
		return nil, fmt.Errorf("DualShock 3 compatibility requires a fixed USB identity")
	}
	d := &DualShock3{report: NeutralReport()}
	if _, err := rand.Read(d.address[:]); err != nil {
		return nil, fmt.Errorf("create DualShock 3 identity: %w", err)
	}
	d.address[0] = d.address[0]&0xfc | 0x02
	d.descriptor = descriptor(hex.EncodeToString(d.address[:]))
	return d, nil
}

func (d *DualShock3) GetDescriptor() *usb.Descriptor { return &d.descriptor }
func (d *DualShock3) VIIPERDeviceType() string       { return "dualshock3" }
func (d *DualShock3) GetDeviceSpecificArgs() map[string]any {
	return map[string]any{"contract": "dualshock3-v1", "inputSize": InputSize}
}

func (d *DualShock3) acquireProducer() chan [2]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.producer != nil {
		return nil
	}
	d.producer = make(chan [2]byte, 1)
	d.producer <- d.motors
	return d.producer
}

func (d *DualShock3) releaseProducer(producer chan [2]byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.producer == producer {
		d.producer = nil
		d.report = NeutralReport()
	}
}

func (d *DualShock3) publish(producer chan [2]byte, report Report) error {
	if report[0] != inputID {
		return fmt.Errorf("invalid DualShock 3 input report ID %#02x", report[0])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if producer != d.producer {
		return fmt.Errorf("stale DualShock 3 producer")
	}
	d.report = report
	return nil
}

func (d *DualShock3) inputReport() Report {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.report
}

func (d *DualShock3) HandleTransfer(ctx context.Context, endpoint, direction uint32, out []byte) []byte {
	if ctx.Err() != nil {
		return nil
	}
	if direction == usbip.DirIn && endpoint == 1 {
		report := d.inputReport()
		return report[:]
	}
	if direction == usbip.DirOut && endpoint == 2 {
		d.handleOutput(out)
	}
	return nil
}

func (d *DualShock3) HandleControl(requestType, request uint8, value, index, length uint16, data []byte) ([]byte, bool) {
	if index != 0 {
		return nil, false
	}
	var response []byte
	switch {
	case requestType == 0xa1 && request == 1:
		switch value {
		case 0x0101:
			report := d.inputReport()
			response = report[:]
		case 0x03f2:
			// A short USB probe reads the controller address. Windows DS3
			// clients can request an extended feature report carrying input.
			if length <= 17 {
				response = make([]byte, 17)
				response[0] = featureIdentity
				copy(response[4:], d.address[:])
			} else {
				report := d.inputReport()
				response = make([]byte, 1+len(report))
				response[0] = featureIdentity
				copy(response[1:], report[:])
			}
		case 0x03f5:
			response = []byte{featureHost, 0, 0, 0, 0, 0, 0, 0}
		default:
			return nil, false
		}
	case requestType == 0x21 && request == 9 && value == 0x0201:
		if len(data) == OutputSize-1 {
			data = append([]byte{inputID}, data...)
		}
		return nil, d.handleOutput(data)
	case requestType == 0x21 && request == 0x0a:
		return nil, true
	default:
		return nil, false
	}
	return response[:min(int(length), len(response))], true
}

func (d *DualShock3) handleOutput(data []byte) bool {
	if len(data) < 6 || data[0] != inputID {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	previous := d.motors
	d.setMotor(0, data[5], data[4])
	var small byte
	if data[3] != 0 {
		small = 255
	}
	d.setMotor(1, small, data[2])
	if previous != d.motors {
		d.sendMotors()
	}
	return true
}

// setMotor and sendMotors are called with mu held.
func (d *DualShock3) setMotor(index int, strength, duration byte) {
	d.revision[index]++
	revision := d.revision[index]
	if timer := d.timers[index]; timer != nil {
		timer.Stop()
		d.timers[index] = nil
	}
	if duration == 0 {
		strength = 0
	}
	d.motors[index] = strength
	if strength != 0 && duration != 0xff {
		d.timers[index] = time.AfterFunc(time.Duration(duration)*10*time.Millisecond, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.revision[index] == revision {
				d.motors[index] = 0
				d.timers[index] = nil
				d.sendMotors()
			}
		})
	}
}

func (d *DualShock3) sendMotors() {
	if d.producer != nil {
		select {
		case <-d.producer:
		default:
		}
		d.producer <- d.motors
	}
}

func descriptor(serial string) usb.Descriptor {
	const analog = hid.MainData | hid.MainVar | hid.MainAbs
	report := hid.ReportDescriptor{Items: []hid.Item{
		hid.UsagePage{Page: hid.UsagePageGenericDesktop},
		hid.Usage{Usage: hid.UsageJoystick},
		hid.Collection{Kind: hid.CollectionApplication, Items: []hid.Item{
			hid.ReportID{ID: inputID},
			hid.ReportSize{Bits: 8}, hid.ReportCount{Count: 1}, hid.Input{Flags: hid.MainConst},
			hid.UsagePage{Page: hid.UsagePageButton},
			hid.UsageMinimum{Min: 1}, hid.UsageMaximum{Max: 17},
			hid.LogicalMinimum{Min: 0}, hid.LogicalMaximum{Max: 1},
			hid.ReportSize{Bits: 1}, hid.ReportCount{Count: 17}, hid.Input{Flags: analog},
			hid.ReportCount{Count: 15}, hid.Input{Flags: hid.MainConst},
			hid.UsagePage{Page: hid.UsagePageGenericDesktop},
			hid.Usage{Usage: hid.UsageX}, hid.Usage{Usage: hid.UsageY},
			hid.Usage{Usage: hid.UsageZ}, hid.Usage{Usage: hid.UsageRz},
			hid.LogicalMaximum{Max: 255},
			hid.ReportSize{Bits: 8}, hid.ReportCount{Count: 4}, hid.Input{Flags: analog},
			hid.UsagePage{Page: 0xff00}, hid.Usage{Usage: 1},
			hid.ReportCount{Count: 39}, hid.Input{Flags: analog},
			hid.Usage{Usage: 2}, hid.ReportCount{Count: OutputSize - 1}, hid.Output{Flags: analog},
			hid.ReportID{ID: featureIdentity},
			hid.Usage{Usage: 3}, hid.ReportCount{Count: InputSize}, hid.Feature{Flags: analog},
			hid.ReportID{ID: featureHost},
			hid.Usage{Usage: 4}, hid.ReportCount{Count: 7}, hid.Feature{Flags: analog},
		}},
	}}
	return usb.Descriptor{
		Device: usb.DeviceDescriptor{
			BcdUSB: 0x0200, BMaxPacketSize0: 64, IDVendor: 0x054c, IDProduct: 0x0268,
			BcdDevice: 0x0100, IManufacturer: 1, IProduct: 2, ISerialNumber: 3, BNumConfigurations: 1, Speed: 2,
		},
		Interfaces: []usb.InterfaceConfig{{
			Descriptor: usb.InterfaceDescriptor{BNumEndpoints: 2, BInterfaceClass: 3},
			HID: &usb.HIDFunction{
				Descriptor:       usb.HIDDescriptor{BcdHID: 0x0111, Descriptors: []usb.HIDSubDescriptor{{Type: usb.ReportDescType}}},
				ReportDescriptor: report,
			},
			Endpoints: []usb.EndpointDescriptor{
				{BEndpointAddress: 0x81, BMAttributes: 3, WMaxPacketSize: 64, BInterval: 1},
				{BEndpointAddress: 0x02, BMAttributes: 3, WMaxPacketSize: 64, BInterval: 1},
			},
		}},
		Strings: map[uint8]string{0: "\u0409", 1: "VIIPER", 2: "VIIPER DualShock 3", 3: serial},
	}
}
