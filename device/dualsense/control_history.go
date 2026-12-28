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
type publishedControlSample struct {
	peaks controlPeaks
	index uint64
	value controlSample
}
type controlHistory struct {
	current   controlSample
	peaks     controlPeaks
	completed atomic.Uint64
	rows      [256]atomic.Pointer[publishedControlSample]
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
			row := publishedControlSample{index: n, value: *r, peaks: h.peaks}
			h.rows[n%uint64(len(h.rows))].Store(&row)
			h.completed.Store(n + 1)
		}
		*r = controlSample{end}
		h.peaks = controlPeaks{end, end}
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

func (h *controlHistory) snapshot() ([]controlSample, []controlPeaks) {
	end := h.completed.Load()
	size := uint64(len(h.rows))
	result := make([]controlSample, 0, min(end, size))
	peaks := make([]controlPeaks, 0, cap(result))
	for i := end - min(end, size); i < end; i++ {
		row := h.rows[i%size].Load()
		// A wrap while reading can replace the oldest row.
		if row != nil && row.index == i {
			result = append(result, row.value)
			peaks = append(peaks, row.peaks)
		}
	}
	return result, peaks
}
