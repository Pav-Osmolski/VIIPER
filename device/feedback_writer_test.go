package device

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRawFeedbackWriterPreservesMotorTransitionsAcrossBackpressure(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	enqueue, stop := NewFeedbackWriter(server)
	defer stop()

	admitted := make(chan struct{})
	go func() {
		enqueue([]byte{50, 25})
		enqueue([]byte{10, 25})
		enqueue([]byte{0, 0})
		close(admitted)
	}()
	select {
	case <-admitted:
	case <-time.After(time.Second):
		t.Fatal("feedback admission waited for the reader")
	}

	require.NoError(t, client.SetReadDeadline(time.Now().Add(time.Second)))
	var received [6]byte
	_, err := io.ReadFull(client, received[:])
	require.NoError(t, err)
	require.Equal(t, [6]byte{50, 25, 10, 25, 0, 0}, received)
}
