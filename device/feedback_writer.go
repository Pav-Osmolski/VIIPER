package device

import (
	"net"
	"time"
)

const (
	feedbackWriterCapacity = 32
	feedbackWriteTimeout   = time.Second
)

// NewFeedbackWriter gives one raw device stream a bounded, ordered feedback
// writer. The USB callback only admits complete packets. When the consumer
// stalls beyond the queue or write deadline, the usual stream recovery runs.
func NewFeedbackWriter(conn net.Conn) (enqueue func([]byte), stop func()) {
	pending := make(chan []byte, feedbackWriterCapacity)
	done := make(chan struct{})
	stopping := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stopping:
				return
			case packet := <-pending:
				if err := conn.SetWriteDeadline(time.Now().Add(feedbackWriteTimeout)); err != nil {
					_ = conn.Close()
					return
				}
				for len(packet) > 0 {
					n, err := conn.Write(packet)
					if err != nil || n <= 0 {
						_ = conn.Close()
						return
					}
					packet = packet[n:]
				}
			}
		}
	}()
	return func(packet []byte) {
			select {
			case <-done:
			case <-stopping:
			case pending <- packet:
			default:
				_ = conn.Close()
			}
		}, func() {
			close(stopping)
			_ = conn.Close()
			<-done
		}
}
