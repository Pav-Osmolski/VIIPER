package dualsense

import (
	"sync/atomic"
	"time"

	"github.com/Alia5/VIIPER/controllerfeedback"
	"github.com/Alia5/VIIPER/device"
)

const (
	playbackStart = iota + 1
	playbackStop
	playbackPipeReset
	playbackFirst
	playbackGap
)

// Samples are [host QPC in microseconds, reason, generation, transfer gap in
// microseconds]. Copy this fixed ring under mediaMu and encode it off the USB
// path. No controller identity, PCM or game data is stored.
type playbackHistory struct {
	events       [64][4]uint64
	count        uint64
	lastTransfer time.Time
	restarts     playbackRestarts
}

func (d *DualSense) notePlayback(reason, gap uint64) {
	if d.hapticsConverter != sonyRearHapticsConverter {
		return
	}
	if now, ok := controllerfeedback.HostMonotonicMicroseconds(); ok {
		d.playbackHistory.record(now, reason, d.speakerMediaGeneration, gap)
	}
}

func (h *playbackHistory) record(now, reason, generation, gap uint64) {
	h.events[h.count%uint64(len(h.events))] = [4]uint64{now, reason, generation, gap}
	h.count++
	h.restarts.record(now, reason)
}

func (h *playbackHistory) snapshot() [][4]uint64 {
	size := uint64(len(h.events))
	n := min(size, h.count)
	result := make([][4]uint64, n)
	for i := range n {
		result[i] = h.events[(h.count-n+i)%size]
	}
	return result
}

type outputPressure struct {
	expired, catchup, stalls, slowestUS, resetTimeouts, controlHigh, controlRejected atomic.Uint64
}

func (p *outputPressure) describe(out map[string]any) {
	out["speakerExpiredMedia"] = p.expired.Load()
	out["speakerRecoveryRetired"] = p.catchup.Load()
	out["speakerWriterStalls"] = p.stalls.Load()
	out["speakerMaxWriteUS"] = p.slowestUS.Load()
	out["speakerResetTimeouts"] = p.resetTimeouts.Load()
	out["speakerControlHighWater"] = p.controlHigh.Load()
	out["speakerControlRejected"] = p.controlRejected.Load()
}

// Only the opted-in mixed writer owns this deadline. If the socket was
// blocked for the entire live queue budget, avoid replaying the remaining
// 100 ms in a burst. Retain two fresh 512-frame periods on both media lanes.
// Never truncate a framed write, a control transition or an archival stream.
func (w *dualSenseOutputWriter) observeMixedWrite(start, end time.Time, ok bool) {
	elapsed := end.Sub(start)
	if !w.timedMixedIO || elapsed <= 0 {
		return
	}
	p := &w.telemetry.pressure
	recordMaximumUint64(&p.slowestUS, uint64(elapsed.Microseconds()))
	if elapsed < device.StreamMediaMaximumQueueAge || !ok {
		return
	}
	p.stalls.Add(1)
	if !w.preserveQueuedMedia {
		const retain = 2 * 512 * time.Second / 48000
		w.recoverAfter = end.Add(-retain)
	}
}
