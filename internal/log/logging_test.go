package log

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestColorHandlerRetainsLoggerContext(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(&colorHandler{w: &output, level: slog.LevelInfo})
	device := logger.With("device", "dualsense")
	device.With("connection", "usbip").Info("attached", "port", 3241)
	device.Info("ready")
	logger.Info("started")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d log lines, want 3", len(lines))
	}
	want := "device=\033[0mdualsense \033[90mconnection=\033[0musbip \033[90mport=\033[0m3241"
	if !strings.Contains(lines[0], want) {
		t.Fatalf("missing ordered context and record attributes: %q", lines[0])
	}
	if !strings.Contains(lines[1], "device=\033[0mdualsense") ||
		strings.Contains(lines[1], "connection=") || strings.Contains(lines[2], "device=") {
		t.Fatalf("derived logger attributes leaked to parents: %q, %q", lines[1], lines[2])
	}
}
