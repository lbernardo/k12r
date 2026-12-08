package api

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/go-logr/logr"
)

// HTTPServer serves the API, the login pages and the kube proxy over TLS.
type HTTPServer struct {
	Addr     string
	Listener net.Listener // optional; overrides Addr (tests)
	Handler  http.Handler
	TLS      *tls.Config
	Log      logr.Logger
}

// NeedLeaderElection is false: every replica serves users.
func (s *HTTPServer) NeedLeaderElection() bool { return false }

func (s *HTTPServer) Start(ctx context.Context) error {
	lis := s.Listener
	if lis == nil {
		var err error
		if lis, err = net.Listen("tcp", s.Addr); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Handler:           s.Handler,
		TLSConfig:         s.TLS,
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: watches and exec sessions are long-lived.
		IdleTimeout: 2 * time.Minute,
		ErrorLog:    nil,
	}
	errs := make(chan error, 1)
	go func() { errs <- srv.Serve(tls.NewListener(lis, s.TLS)) }()
	s.Log.Info("Serving HTTPS", "address", lis.Addr().String())
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
