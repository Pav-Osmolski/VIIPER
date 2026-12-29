package dualsense

import "testing"

func TestControlHistoryPausesAndResume(t *testing.T) {
	var h controlHistory
	h.observe(0, 1, 2, true)
	h.observe(2, 1, 2, true)
	h.observe(1, 3, 2, true)
	h.observe(1, 10, 20, false)
	h.observe(250000, 250017, 250019, true)
	if rows, peaks, _ := h.snapshot(); len(rows) != 0 || len(peaks) != 0 {
		t.Fatal("exported a partial window")
	}
	h.observe(250019, 250020, 250020, true)
	want := controlSample{20, 250019, 2, 1, 17, 10}
	if got, peaks, _ := h.snapshot(); len(got) != 1 || got[0] != want || len(peaks) != 1 || peaks[0] != (controlPeaks{250019, 20}) {
		t.Fatal(got)
	}
	// A pause is not a socket stall. Never infer either duration from a gap.
	h.observe(5_000_000, 5_000_005, 5_000_006, false)
	if got, peaks, _ := h.snapshot(); len(got) != 2 || peaks[1] != (controlPeaks{250020, 250020}) || got[1] != (controlSample{250020, 250020, 1, 1, 1, 0}) {
		t.Fatal(got)
	}
}

func TestControlHistoryBoundedAndConcurrent(t *testing.T) {
	var p outputPressure
	done := make(chan struct{})
	go func() {
		defer close(done)
		for n := uint64(1); n <= 1025; n++ {
			end := n * 250000
			p.controls.observe(end-3, end-2, end, true)
		}
	}()
	for {
		rows, peaks, bursts := p.controls.snapshot()
		if len(rows) != len(peaks) || len(rows) != len(bursts) {
			t.Fatal("partial snapshot")
		}
		for i, r := range rows {
			if bursts[i] != (controlBurst{r[0], 1}) || peaks[i] != (controlPeaks{r[0], r[0]}) {
				t.Fatal("mismatched maxima", r, peaks[i])
			}
			if r[0] != r[1] || r[2] != 1 || r[3] != 1 || r[4] != 1 || r[5] != 2 {
				t.Fatal(r)
			}
		}
		select {
		case <-done:
			m := map[string]any{}
			p.describe(m)
			got := m["speakerControlWindows"].([]controlSample)
			if len(m["speakerControlBursts"].([]controlBurst)) != len(got) || len(m["speakerControlPeaks"].([]controlPeaks)) != len(got) {
				t.Fatal("mismatched snapshot")
			}
			if len(got) != controlHistoryWindows || got[0][0] != (1025-controlHistoryWindows)*250000 || got[len(got)-1][0] != 1024*250000 {
				t.Fatal(len(got), got[0])
			}
			return
		default:
		}
	}
}

func TestControlPeaksRespectTiesAndDiscardRegressedClockWindow(t *testing.T) {
	var h controlHistory
	h.observe(1, 10, 20, true)
	h.observe(30, 39, 49, false)
	h.observe(250021, 250021, 250022, true)
	h.observe(50, 50, 50, true)
	h.observe(250049, 250050, 250051, true)
	rows, peaks, _ := h.snapshot()
	if len(rows) != 2 || peaks[0] != (controlPeaks{20, 20}) || peaks[1] != (controlPeaks{50, 50}) {
		t.Fatal(rows, peaks)
	}
}

func TestControlBurstSpansBucketsAndExpiresWithoutChangingQueueTiming(t *testing.T) {
	var h controlHistory
	for _, at := range []uint64{1, 239334, 240000, 249999, 250001, 250002, 500002} {
		h.observe(at, at, at, true)
	}
	rows, _, bursts := h.snapshot()
	if len(bursts) != 2 || bursts[0] != (controlBurst{249999, 3}) ||
		bursts[1] != (controlBurst{250002, 4}) || rows[1] != (controlSample{250001, 250002, 2, 2, 0, 0}) {
		t.Fatal(rows, bursts)
	}
}

func TestControlBurstSaturatesAndResets(t *testing.T) {
	var h controlHistory
	for n := uint64(0); n < 120; n++ {
		h.observe(2, 2, 100+n, true)
	}
	h.observe(1, 1, 250100, true)
	h.observe(1, 1, 25, false) // regressed clock
	h.observe(1, 1, 250025, true)
	_, _, bursts := h.snapshot()
	if len(bursts) != 2 || bursts[0] != (controlBurst{163, 64}) || bursts[1] != (controlBurst{25, 1}) {
		t.Fatal(bursts)
	}
}
