package dualsense

import "github.com/Alia5/VIIPER/usb"

// USB lifecycle requests are separate from the shorter speakerEvents ring,
// where data transfers and gaps would hide the start of a restart burst.
// Each entry is [host QPC us, request kind, resulting media generation].
// The capture establishes the origin at the USB boundary. Windows sessions
// must be correlated separately to identify the game using the device.
const (
	requestStart            = iota + 1 // SET_INTERFACE, alt 1
	requestStop                        // SET_INTERFACE, alt 0
	requestClearHalt                   // CLEAR_FEATURE(ENDPOINT_HALT)
	requestConfigure                   // SET_CONFIGURATION reset all interfaces
	requestDisconnect                  // USB/IP stream ended
	requestReselectActive              // SET_INTERFACE, already at alt 1
	requestReselectInactive            // SET_INTERFACE, already at alt 0
)

type playbackRequests struct {
	rows                                                                         [1024][3]uint64
	count, activations, deactivations, reselections, configurations, disconnects uint64
	firstBurst                                                                   [64][3]uint64
	firstCount                                                                   int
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

// Keep the original interface event history for older readers, but only a
// real inactive -> active -> inactive transition can complete a short cycle.
func (h *playbackHistory) selectAlt(r *playbackRequests, us, generation uint64, before, after bool, reason usb.InterfaceResetReason) {
	event := uint64(playbackStop)
	if after {
		event = playbackStart
	}
	h.appendEvent(us, event, generation, 0)
	if reason != 0 || before == after {
		h.restarts.clearWindow()
	} else {
		h.restarts.record(us, event)
	}
	if r == nil {
		return
	}
	var kind uint64
	switch {
	case reason == usb.InterfaceResetConfiguration:
		kind = requestConfigure
		r.configurations++
	case reason == usb.InterfaceResetDisconnect:
		kind = requestDisconnect
		r.disconnects++
	case before == after:
		kind = requestReselectInactive
		if after {
			kind = requestReselectActive
		}
		r.reselections++
	case after:
		kind = requestStart
		r.activations++
	default:
		kind = requestStop
		r.deactivations++
	}
	r.record(us, kind, generation)
	if kind == requestStop && r.firstCount == 0 && h.restarts.streak == restartBurstMinimum {
		// Freeze the triggering stop and its lead-in once per virtual device.
		// Reconnects of the API stream must not overwrite this evidence.
		r.firstCount = int(min(r.count, uint64(len(r.firstBurst))))
		r.copyLatest(r.firstBurst[:r.firstCount])
	}
}

func (r *playbackRequests) copyLatest(dst [][3]uint64) {
	start := r.count - uint64(len(dst))
	for i := range dst {
		dst[i] = r.rows[(start+uint64(i))%uint64(len(r.rows))]
	}
}

func (r *playbackRequests) describe(out map[string]any) {
	rows := make([][3]uint64, min(uint64(len(r.rows)), r.count))
	r.copyLatest(rows)
	// Older consumers understand only kinds 1–5 in the rolling history.
	for i := range rows {
		switch rows[i][1] {
		case requestReselectActive:
			rows[i][1] = requestStart
		case requestReselectInactive:
			rows[i][1] = requestStop
		}
	}
	burst := make([][3]uint64, r.firstCount)
	copy(burst, r.firstBurst[:r.firstCount])
	var start, trigger uint64
	// All non-transitions break a streak, so its last 2*N requests are
	// precisely the N consecutive start/stop pairs that triggered it.
	if len(burst) >= 2*restartBurstMinimum {
		start = burst[len(burst)-2*restartBurstMinimum][0]
		trigger = burst[len(burst)-1][0]
	}
	out["speakerUsbFirstBurstRequests"] = burst
	out["speakerUsbFirstBurstStartUs"] = start
	out["speakerUsbFirstBurstTriggerUs"] = trigger
	out["speakerUsbRequests"] = rows
	out["speakerUsbRequestCount"] = r.count
	out["speakerUsbActivations"] = r.activations
	out["speakerUsbDeactivations"] = r.deactivations
	out["speakerUsbReselections"] = r.reselections
	out["speakerUsbConfigurationResets"] = r.configurations
	out["speakerUsbDisconnectResets"] = r.disconnects
}
