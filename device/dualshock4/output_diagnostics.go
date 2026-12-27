package dualshock4

// Device lifetime totals for the diagnostic client. Inspect report 0x05
// before merging it with the previous state. In particular a light-only
// update can contain arbitrary motor bytes, or inherit a previous hit.
// All accesses are under DualShock4.mtx. No USB data is retained.
type outputDiagnostics struct {
	MotorOn    uint64 `json:"motorOn"`
	MotorOff   uint64 `json:"motorOff"`
	Other      uint64 `json:"other"`
	Unflagged  uint64 `json:"unflagged"`
	Invalid    uint64 `json:"invalid"`
	Rejected   uint64 `json:"rejected"`
	AdmittedOn uint64 `json:"admittedOn"`
}

func (s *outputDiagnostics) record(data []byte, accepted bool) {
	if !accepted {
		s.Rejected++
	}
	nonzero := data[4]|data[5] != 0
	switch {
	case data[1]&1 == 0:
		s.Other++
		if nonzero {
			s.Unflagged++
		}
	case nonzero:
		s.MotorOn++
		if accepted {
			s.AdmittedOn++
		}
	default:
		s.MotorOff++
	}
}
