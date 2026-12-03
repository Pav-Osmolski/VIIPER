package dualshock3

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/Alia5/VIIPER/device"
	"github.com/Alia5/VIIPER/internal/server/api"
	"github.com/Alia5/VIIPER/usb"
)

func init() { api.RegisterDevice("dualshock3", handler{}) }

type handler struct{}

func (handler) CreateDevice(options *device.CreateOptions) (usb.Device, error) {
	return New(options)
}

func (handler) UpdateMetaState(_ string, _ *usb.Device) error {
	return fmt.Errorf("dualshock3 has no metadata commands")
}

func (handler) StreamHandler() api.StreamHandlerFunc {
	return func(conn net.Conn, ptr *usb.Device, _ *slog.Logger) error {
		if ptr == nil || *ptr == nil {
			return fmt.Errorf("missing DualShock 3 device")
		}
		d, ok := (*ptr).(*DualShock3)
		if !ok {
			return fmt.Errorf("unexpected DualShock 3 device")
		}
		motors := d.acquireProducer()
		if motors == nil {
			return fmt.Errorf("DualShock 3 producer is already connected")
		}
		defer d.releaseProducer(motors)
		done := make(chan struct{})
		writerStopped := make(chan struct{})
		go func() {
			defer close(writerStopped)
			for {
				select {
				case <-done:
					return
				case motor := <-motors:
					_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
					if _, err := conn.Write(motor[:]); err != nil {
						_ = conn.Close()
						return
					}
				}
			}
		}()
		defer func() {
			close(done)
			_ = conn.SetWriteDeadline(time.Now())
			<-writerStopped
		}()
		for {
			var input Report
			if _, err := io.ReadFull(conn, input[:]); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			if err := d.publish(motors, input); err != nil {
				return err
			}
		}
	}
}
