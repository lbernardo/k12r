package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-logr/logr"
	"github.com/hashicorp/yamux"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// ClientConfig configures the agent side of the tunnel.
type ClientConfig struct {
	Address    string // manager tunnel endpoint, host:port
	Cluster    string
	Token      string
	TLS        *tls.Config
	MinBackoff time.Duration // default 1s
	MaxBackoff time.Duration // default 30s
}

func (c ClientConfig) backoffBounds() (time.Duration, time.Duration) {
	lo, hi := c.MinBackoff, c.MaxBackoff
	if lo <= 0 {
		lo = time.Second
	}
	if hi < lo {
		hi = 30 * time.Second
	}
	return lo, hi
}

// Dial opens one authenticated tunnel and returns the agent's yamux session,
// on which the manager opens streams.
func Dial(ctx context.Context, cfg ClientConfig) (*yamux.Session, error) {
	conn, err := grpc.NewClient(cfg.Address,
		grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 10 * time.Second, PermitWithoutStream: true}),
	)
	if err != nil {
		return nil, fmt.Errorf("create grpc client: %w", err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	streamCtx = metadata.AppendToOutgoingContext(streamCtx, ClusterHeader, cfg.Cluster, "authorization", "Bearer "+cfg.Token)
	cleanup := func() {
		cancel()
		_ = conn.Close()
	}

	stream, err := conn.NewStream(streamCtx, &serviceDesc.Streams[0], connectMethod)
	if err != nil {
		cleanup()
		return nil, err
	}
	header, err := stream.Header()
	if err != nil {
		cleanup()
		return nil, err
	}
	if len(header.Get(readyHeader)) == 0 {
		// Header() returns empty metadata when the server ends the stream with
		// an error (trailers-only response); RecvMsg surfaces that status.
		err := stream.RecvMsg(&wrapperspb.BytesValue{})
		cleanup()
		if err == nil {
			err = errors.New("tunnel rejected without status")
		}
		return nil, err
	}

	// Cancelling the stream context ends the stream; CloseSend is not safe to
	// call concurrently with SendMsg.
	sc := newStreamConn(stream, cleanup)
	sess, err := yamux.Server(sc, yamuxConfig())
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("start session: %w", err)
	}
	return sess, nil
}

// Serve keeps a tunnel to the manager open, serving handler on it, and reconnects
// with exponential backoff until ctx is done. It logs to the logger carried by ctx.
func Serve(ctx context.Context, cfg ClientConfig, handler http.Handler) error {
	log := logr.FromContextOrDiscard(ctx)
	minBackoff, maxBackoff := cfg.backoffBounds()
	backoff := minBackoff
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}

	for {
		sess, err := Dial(ctx, cfg)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Error(err, "tunnel connection failed", "retryIn", backoff.String())
			if !wait(backoff) {
				return nil
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = minBackoff
		log.Info("tunnel connected", "manager", cfg.Address)

		stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
		srv := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
		_ = srv.Serve(sess) // returns when the session closes
		stop()
		_ = sess.Close()

		if ctx.Err() != nil {
			return nil
		}
		log.Info("tunnel disconnected, reconnecting")
		if !wait(minBackoff) {
			return nil
		}
	}
}
