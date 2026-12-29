package dualsense

import "github.com/Alia5/VIIPER/usb"

// USB lifecycle requests are separate from the shorter speakerEvents ring,
// where data transfers and gaps would hide the start of a restart burst.
// Each entry is [host QPC us, request kind, resulting media generation].
// The capture establishes the origin at the USB boundary. Windows sessions
// must be correlated separately to identify the game using the device.
const (
	requestStart      = iota + 1 // SET_INTERFACE, alt 1
	requestStop                  // SET_INTERFACE, alt 0
	requestClearHalt             // CLEAR_FEATURE(ENDPOINT_HALT)
	requestConfigure             // SET_CONFIGURATION reset all interfaces
	requestDisconnect            // USB/IP stream ended
)

type playbackRequests struct {
	rows                                                                         [1024][3]uint64
	count, activations, deactivations, reselections, configurations, disconnects uint64
}

// The media lock serializes requests with generation changes. No allocation,
// I/O, audio samples or change to the USB reply on the control path.
func (r *playbackRequests) record(us, kind, generation uint64) {
	if r == nil {
		return
	}
	r.rows[r.count%uint64(len(r.rows))] = [3]uint64{us, kind, generation}
	r.count++
}

func (r *playbackRequests) selectAlt(us, generation uint64, before, after bool, reason usb.InterfaceResetReason) {
	if r == nil {
		return
	}
	kind := uint64(requestStop)
	switch reason {
	case usb.InterfaceResetConfiguration:
		kind = requestConfigure
		r.configurations++
	case usb.InterfaceResetDisconnect:
		kind = requestDisconnect
		r.disconnects++
	default:
		if after {
			kind = requestStart
		}
		switch {
		case before == after:
			r.reselections++
		case after:
			r.activations++
		default:
			r.deactivations++
		}
	}
	r.record(us, kind, generation)
}

func (r *playbackRequests) describe(out map[string]any) {
	size := uint64(len(r.rows))
	n := min(size, r.count)
	rows := make([][3]uint64, n)
	for i := range n {
		rows[i] = r.rows[(r.count-n+i)%size]
	}
	out["speakerUsbRequests"] = rows
	out["speakerUsbRequestCount"] = r.count
	out["speakerUsbActivations"] = r.activations
	out["speakerUsbDeactivations"] = r.deactivations
	out["speakerUsbReselections"] = r.reselections
	out["speakerUsbConfigurationResets"] = r.configurations
	out["speakerUsbDisconnectResets"] = r.disconnects
}
