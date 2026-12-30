package dualsense

import (
	"encoding/binary"
	"sync/atomic"
)

func peak16(b []byte) uint64 {
	v := int32(int16(binary.LittleEndian.Uint16(b)))
	return uint64(max(v, -v))
}

// Under mediaMu, before endpoint gain and conversion. Keep only magnitudes,
// not PCM. Split on generation, even inside a 250 ms bucket. The first and
// last QPC times let clients exclude buckets crossing capture boundaries.
type usbLevels struct {
	rows  [128][6]uint64
	count uint64
}

func (u *usbLevels) observe(us, generation uint64, pcm []byte) {
	if us == 0 || generation == 0 || len(pcm) < USBHapticsAudioFrameSize {
		return
	}
	n := uint64(len(u.rows))
	row := &u.rows[(u.count-1)%n]
	if u.count == 0 || row[2] != generation || us < row[1] || us-row[0] >= 250000 {
		row = &u.rows[u.count%n]
		u.count++
		*row = [6]uint64{us, us, generation}
	}
	row[1] = us
	row[3]++
	for ; len(pcm) >= USBHapticsAudioFrameSize; pcm = pcm[USBHapticsAudioFrameSize:] {
		row[4] = max(row[4], peak16(pcm), peak16(pcm[2:]))
		row[5] = max(row[5], peak16(pcm[4:]), peak16(pcm[6:]))
	}
}

func (u *usbLevels) snapshot() [][6]uint64 {
	n := uint64(len(u.rows))
	result := make([][6]uint64, min(u.count, n))
	for i := range result {
		result[i] = u.rows[(u.count-uint64(len(result))+uint64(i))%n]
	}
	return result
}

// A single serial writer publishes only completely written mixed frames.
// Read the slot tag twice so a concurrent wrap cannot join two reports.
type sentLevels struct {
	index atomic.Uint64
	rows  [64]struct{ tag, at, value atomic.Uint64 }
}

func (s *sentLevels) observe(us uint64, sequence uint32, payload []byte) {
	if us == 0 || len(payload) != dualSenseAtomicFeedbackPrefix+OutputStateV5Size+dualSenseV5SpeakerPayloadSize ||
		binary.LittleEndian.Uint16(payload) != OutputStateV5Size {
		return
	}
	var peak uint64
	for b := payload[dualSenseAtomicFeedbackPrefix+OutputStateV5Size:]; len(b) >= 2; b = b[2:] {
		peak = max(peak, peak16(b))
	}
	i := s.index.Load()
	r := &s.rows[i%uint64(len(s.rows))]
	r.tag.Store(0)
	r.at.Store(us)
	r.value.Store(uint64(sequence)<<32 | peak)
	r.tag.Store(i + 1)
	s.index.Store(i + 1)
}

func (s *sentLevels) snapshot() [][3]uint64 {
	end, n := s.index.Load(), uint64(len(s.rows))
	rows := make([][3]uint64, 0, min(end, n))
	for i := end - min(end, n); i < end; i++ {
		r := &s.rows[i%n]
		if r.tag.Load() != i+1 {
			continue
		}
		us, v := r.at.Load(), r.value.Load()
		if r.tag.Load() == i+1 {
			rows = append(rows, [3]uint64{us, v >> 32, v & 0xffffffff})
		}
	}
	return rows
}
