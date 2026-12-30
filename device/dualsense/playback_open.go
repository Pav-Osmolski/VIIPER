package dualsense

import (
	"sync/atomic"

	"github.com/Alia5/VIIPER/controllerfeedback"
)

// One virtual device, not one interface selection. Keep the first milestones
// even after a restart burst has wrapped the transfer ring. Times are raw
// host QPC microseconds. Zero means the event has not been observed.
type playbackOpen struct {
	created, selected, first, firstBytes, firstAlt, firstGeneration uint64
	waiting, empty, badFrames, withoutSink, selectedWithoutSink     uint64
}

// callbackMu owns registration, mediaMu owns USB delivery. Never nest them
// for telemetry. The callback being installed does not imply a socket write.
type playbackSink struct {
	first atomic.Uint64
	// Count accepted audio callback registrations separately from Windows
	// interface selections. Transport recovery can replace a live callback.
	bindings atomic.Uint64
	attached atomic.Bool
}

func (d *DualSense) measuresPlayback() bool {
	return d.playbackDiagnostics || d.hapticsConverter == sonyRearHapticsConverter
}

func (d *DualSense) markPlaybackSink(active bool) {
	if !d.measuresPlayback() {
		return
	}
	if active {
		d.playbackSink.bindings.Add(1)
	}
	if active && d.playbackSink.first.Load() == 0 {
		if us, ok := controllerfeedback.HostMonotonicMicroseconds(); ok {
			d.playbackSink.first.CompareAndSwap(0, us)
		}
	}
	d.playbackSink.attached.Store(active)
}

func (o *playbackOpen) selectAlt(us, alt, generation uint64, attached bool) {
	if o.waiting != 0 {
		o.empty++
		o.waiting = 0
	}
	if alt == 0 {
		return
	}
	if o.selected == 0 {
		o.selected, o.firstAlt, o.firstGeneration = us, alt, generation
	}
	if !attached {
		o.selectedWithoutSink++
	}
	o.waiting = generation
}

func (o *playbackOpen) transfer(us, generation uint64, n int, attached bool) {
	if n < USBHapticsAudioFrameSize || n%USBHapticsAudioFrameSize != 0 {
		o.badFrames++
		return
	}
	if !attached {
		o.withoutSink++
	}
	if o.waiting == generation {
		o.waiting = 0
	}
	if o.first == 0 {
		o.first, o.firstBytes = us, uint64(n)
	}
}

func (o playbackOpen) describe(out map[string]any, sink uint64) {
	out["speakerCreatedUs"] = o.created
	out["speakerCallbackUs"] = sink
	out["speakerSelectedUs"] = o.selected
	out["speakerFirstPCMUs"] = o.first
	out["speakerFirstPCMBytes"] = o.firstBytes
	out["speakerFirstAlt"] = o.firstAlt
	out["speakerFirstGeneration"] = o.firstGeneration
	out["speakerStartsWithoutCallback"] = o.selectedWithoutSink
	out["speakerTransfersWithoutCallback"] = o.withoutSink
	out["speakerEmptySelections"] = o.empty
	out["speakerUnalignedTransfers"] = o.badFrames
	// USB wire format, distinct from the application's requested WASAPI format.
	out["speakerWireRate"] = USBHapticsAudioSampleRate
	out["speakerWireChannels"] = USBHapticsAudioChannels
	out["speakerWireBits"] = USBHapticsAudioBytesPerSample * 8
}
