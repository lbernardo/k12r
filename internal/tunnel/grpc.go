// Package tunnel carries manager-to-agent traffic over a reverse tunnel: the agent
// dials the manager with a bidirectional gRPC stream, and yamux multiplexes
// independent streams on top of it. The manager is the yamux client.
package tunnel

import (
	"io"

	"github.com/hashicorp/yamux"
	"google.golang.org/grpc"
)

const (
	// ClusterHeader carries the Cluster name in the gRPC metadata.
	ClusterHeader = "x-k12r-cluster"
	// readyHeader is sent by the server once the agent is authenticated.
	readyHeader   = "x-k12r-tunnel"
	connectMethod = "/k12r.tunnel.v1.Tunnel/Connect"
)

// tunnelService is implemented by Server.
type tunnelService interface {
	Connect(stream grpc.ServerStream) error
}

// serviceDesc is written by hand so no protoc step is needed: frames are
// google.protobuf.BytesValue messages.
var serviceDesc = grpc.ServiceDesc{
	ServiceName: "k12r.tunnel.v1.Tunnel",
	HandlerType: (*tunnelService)(nil),
	Streams: []grpc.StreamDesc{{
		StreamName:    "Connect",
		Handler:       func(srv any, stream grpc.ServerStream) error { return srv.(tunnelService).Connect(stream) },
		ServerStreams: true,
		ClientStreams: true,
	}},
	Metadata: "k12r/tunnel/v1",
}

func yamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	return c
}
