package dualsense

import "sync/atomic"

// The mixed writer is the sole producer. Keep completed 250 ms windows
// independently of audio so a paused game's commands can be compared with
// the first active second. No payloads are retained or added to the stream.
// Fields: first and last completion QPC in us, total, ordered lane count,
// maximum enqueue-to-write and maximum socket write in us.
type controlSample [6]uint64

// Completion timestamps (us) of the two maxima in the same window.
// Export separately so existing clients can still read the six-field rows.
type controlPeaks [2]uint64

// Timestamp of the first maximum and number of completed control writes
// in the trailing 512-frame interval at 48 kHz. Keep the rolling count across
// bucket boundaries. Saturate at 64 even if a stalled socket suddenly drains.
type controlBurst [2]uint64

const controlHistoryWindows = 320 // 80 s, including the diagnostic return to Auto

type publishedControlSample struct {
	burst controlBurst
	peaks controlPeaks
	index uint64
	value controlSample
}
type controlHistory struct {
	current    controlSample
	peaks      controlPeaks
	completed  atomic.Uint64
	burst      controlBurst
	recent     [64]uint64
	head, size int
	rows       [controlHistoryWindows]atomic.Pointer[publishedControlSample]
}

func (h *controlHistory) observe(queued, start, end uint64, ordered bool) {
	if queued == 0 || start < queued || end < start {
		return
	}
	r := &h.current
	if r[0] == 0 || end < r[1] || end-r[0] >= 250_000 {
		if r[0] != 0 && end >= r[1] {
			// Publish a single immutable copy per window. Readers never
			// acquire the socket writer's locks or see a partially filled row.
			n := h.completed.Load()
			row := publishedControlSample{index: n, value: *r, peaks: h.peaks, burst: h.burst}
			h.rows[n%uint64(len(h.rows))].Store(&row)
			h.completed.Store(n + 1)
		}
		if end < r[1] {
			h.head, h.size = 0, 0
		}
		h.burst = controlBurst{}
		*r = controlSample{end}
		h.peaks = controlPeaks{end, end}
	}
	// No extra clock read, lock or per-command allocation on the writer.
	for h.size > 0 && (h.size == len(h.recent) || end-h.recent[h.head] >= 10667) {
		h.head = (h.head + 1) % len(h.recent)
		h.size--
	}
	h.recent[(h.head+h.size)%len(h.recent)] = end
	h.size++
	if uint64(h.size) > h.burst[1] {
		h.burst = controlBurst{end, uint64(h.size)}
	}
	r[1] = end
	r[2]++
	if ordered {
		r[3]++
	}
	if elapsed := start - queued; elapsed > r[4] {
		r[4], h.peaks[0] = elapsed, end
	}
	if elapsed := end - start; elapsed > r[5] {
		r[5], h.peaks[1] = elapsed, end
	}
}

func (h *controlHistory) snapshot() ([]controlSample, []controlPeaks, []controlBurst) {
	end := h.completed.Load()
	size := uint64(len(h.rows))
	result := make([]controlSample, 0, min(end, size))
	peaks := make([]controlPeaks, 0, cap(result))
	bursts := make([]controlBurst, 0, cap(result))
	for i := end - min(end, size); i < end; i++ {
		row := h.rows[i%size].Load()
		// A wrap while reading can replace the oldest row.
		if row != nil && row.index == i {
			result = append(result, row.value)
			peaks = append(peaks, row.peaks)
			bursts = append(bursts, row.burst)
		}
	}
	return result, peaks, bursts
}
