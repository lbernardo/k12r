package tunnel

import (
	"sync"

	"google.golang.org/protobuf/types/known/wrapperspb"
)

// grpcStream is the subset shared by grpc.ServerStream and grpc.ClientStream.
type grpcStream interface {
	SendMsg(m any) error
	RecvMsg(m any) error
}

// streamConn adapts a bidirectional gRPC stream of BytesValue frames into the
// io.ReadWriteCloser that yamux multiplexes over.
type streamConn struct {
	stream    grpcStream
	onClose   func()
	closeOnce sync.Once
	writeMu   sync.Mutex
	buf       []byte
}

func newStreamConn(s grpcStream, onClose func()) *streamConn {
	return &streamConn{stream: s, onClose: onClose}
}

// Read is only called from yamux's single receive loop.
func (c *streamConn) Read(p []byte) (int, error) {
	if len(c.buf) == 0 {
		var m wrapperspb.BytesValue
		if err := c.stream.RecvMsg(&m); err != nil {
			return 0, err
		}
		c.buf = m.GetValue()
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

func (c *streamConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.stream.SendMsg(&wrapperspb.BytesValue{Value: p}); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *streamConn) Close() error {
	c.closeOnce.Do(c.onClose)
	return nil
}
