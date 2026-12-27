package dualsense

// The USB host owns alternate settings. Observe completed, short activations
// without changing USB replies, resetting the stream again or keeping PCM.
// The clock and lock are the same as playbackHistory (host QPC, mediaMu).
const (
	restartBurstMinimum = 8
	restartMaxOnUS      = 100_000
	restartMaxOffUS     = 80_000
	restartMaxPeriodUS  = 125_000
)

type playbackRestarts struct {
	start, previous, last        uint64
	transferred                  bool
	streak, peak, bursts, cycles uint64
}

func (r *playbackRestarts) clearWindow() {
	r.start, r.previous, r.streak = 0, 0, 0
	r.transferred = false
}

func (r *playbackRestarts) record(now, reason uint64) {
	switch reason {
	case playbackStart:
		// Re-selecting an active interface is not a paired stop and start.
		if r.start != 0 || now <= r.previous || now-r.previous > restartMaxOffUS {
			r.clearWindow()
		}
		r.start = now
		r.transferred = false
	case playbackFirst:
		r.transferred = r.start != 0 && now >= r.start
	case playbackStop:
		if !r.transferred || now <= r.start || now-r.start > restartMaxOnUS {
			r.clearWindow()
			return
		}
		if r.previous == 0 || now-r.previous > restartMaxPeriodUS {
			r.streak = 0
		}
		r.streak++
		r.cycles++
		r.peak = max(r.peak, r.streak)
		if r.streak == restartBurstMinimum {
			r.bursts++
		}
		r.previous, r.last = now, now
		r.start, r.transferred = 0, false
	case playbackPipeReset, playbackGap:
		r.clearWindow()
	}
}

// Last completed cycle is timestamped. Readers check its age even when no
// further USB requests arrive. The threshold is advertised by the producer.
func (r playbackRestarts) describe(out map[string]any) {
	out["speakerRestartThreshold"] = uint64(restartBurstMinimum)
	out["speakerRestartStreak"] = r.streak
	out["speakerRestartLastUs"] = r.last
	out["speakerRestartPeak"] = r.peak
	out["speakerRestartBursts"] = r.bursts
	out["speakerShortCycles"] = r.cycles
}
