package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/hashicorp/yamux"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Authenticator validates an agent's credentials for a cluster.
type Authenticator interface {
	Authenticate(ctx context.Context, cluster, token string) error
}

// Server accepts agent tunnels. It implements manager.Runnable.
type Server struct {
	Addr     string
	Listener net.Listener // optional, overrides Addr
	TLS      *tls.Config
	Auth     Authenticator
	Registry *Registry
	Log      logr.Logger
}

// NeedLeaderElection is false: every replica must accept tunnels.
func (s *Server) NeedLeaderElection() bool { return false }

func (s *Server) Start(ctx context.Context) error {
	lis := s.Listener
	if lis == nil {
		var err error
		if lis, err = net.Listen("tcp", s.Addr); err != nil {
			return fmt.Errorf("listen on %s: %w", s.Addr, err)
		}
	}
	gs := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(s.TLS)),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 10 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
	)
	gs.RegisterService(&serviceDesc, s)
	go func() {
		<-ctx.Done()
		gs.Stop() // tunnels are long-lived: no graceful drain
	}()
	s.Log.Info("tunnel server listening", "address", lis.Addr().String())
	if err := gs.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("serve tunnel: %w", err)
	}
	return nil
}

func firstValue(md metadata.MD, key string) string {
	if v := md.Get(key); len(v) > 0 {
		return v[0]
	}
	return ""
}

// Connect authenticates the agent and keeps its yamux session registered until
// either side disconnects.
func (s *Server) Connect(stream grpc.ServerStream) error {
	ctx := stream.Context()
	md, _ := metadata.FromIncomingContext(ctx)
	cluster := firstValue(md, ClusterHeader)
	token := strings.TrimPrefix(firstValue(md, "authorization"), "Bearer ")
	if cluster == "" || token == "" {
		return status.Error(codes.Unauthenticated, "missing cluster or token")
	}
	if err := s.Auth.Authenticate(ctx, cluster, token); err != nil {
		s.Log.Info("rejected agent", "cluster", cluster, "reason", err.Error())
		return status.Error(codes.Unauthenticated, "invalid cluster credentials")
	}
	if err := stream.SendHeader(metadata.Pairs(readyHeader, "ok")); err != nil {
		return err
	}

	done := make(chan struct{})
	conn := newStreamConn(stream, func() { close(done) })
	sess, err := yamux.Client(conn, yamuxConfig())
	if err != nil {
		return status.Errorf(codes.Internal, "start session: %v", err)
	}
	s.Registry.add(cluster, sess)
	defer s.Registry.remove(cluster, sess)
	s.Log.Info("agent connected", "cluster", cluster)

	select {
	case <-sess.CloseChan():
	case <-ctx.Done():
	case <-done:
	}
	// Close asynchronously: yamux's Close waits for its receive loop, which
	// only ends once this handler returns and the gRPC stream is torn down.
	go func() { _ = sess.Close() }()
	s.Log.Info("agent disconnected", "cluster", cluster)
	return nil
}
