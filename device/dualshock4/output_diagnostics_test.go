package dualshock4

import (
	"encoding/json"
	"testing"
)

func TestOutputDiagnosticsCountRequestsBeforeMerge(t *testing.T) {
	for _, ep := range []uint8{0, EndpointOut} {
		d, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		accept := true
		var last OutputState
		_, ok := d.setFramedOutputCallbacks(func(out OutputState) bool { last = out; return accept }, nil, nil, nil)
		if !ok {
			t.Fatal("register")
		}
		send := func(p []byte, want bool) {
			t.Helper()
			if handled, accepted := d.TryHandleOutputCommand(ep, auditOutputSetup(p), p); !handled || accepted != want {
				t.Fatalf("handled=%v accepted=%v", handled, accepted)
			}
		}
		light := auditOutputReport(33, 0, 55)
		light[1] = 2
		for range 6 {
			send(light, true)
		}
		if last.RumbleSmall != 0 || last.RumbleLarge != 0 || last.LedRed != 55 {
			t.Fatal(last)
		}
		hit := auditOutputReport(4, 12, 44)
		send(hit, true)
		send(light, true)
		if last.RumbleSmall != 4 || last.RumbleLarge != 12 {
			t.Fatal(last)
		}
		send(auditOutputReport(0, 0, 22), true)
		send(hit[:6], false)
		accept = false
		send(hit, false)
		if d.outputState.RumbleSmall != 0 || d.outputState.RumbleLarge != 0 {
			t.Fatal("rejection changed output")
		}
		snapshot := d.GetDeviceSpecificArgs()["ds4Output"]
		blob, err := json.Marshal(snapshot)
		if err != nil || string(blob) != `{"motorOn":2,"motorOff":1,"other":7,"unflagged":7,"invalid":1,"rejected":1,"admittedOn":1}` {
			t.Fatalf("bad diagnostic snapshot: %s", blob)
		}
		other, _ := New(nil)
		if other.GetDeviceSpecificArgs()["ds4Output"] != (outputDiagnostics{}) {
			t.Fatal("another device's reports leaked")
		}
	}
}
