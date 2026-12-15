package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/discovery"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/tunnel"
)

type agentOptions struct {
	managerAddress string
	cluster        string
	tokenFile      string
	caFile         string
	serverName     string
	zap            zap.Options
}

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := newCommand().Execute(); err != nil {
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var o agentOptions
	cmd := &cobra.Command{
		Use:          "k12r-agent",
		Short:        "Run the k12r agent inside a target cluster",
		SilenceUsage: true,
		Version:      version,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runAgent(o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.managerAddress, "manager-address", os.Getenv("K12R_MANAGER_ADDRESS"),
		"Tunnel endpoint of the k12r manager, host:port (env K12R_MANAGER_ADDRESS)")
	f.StringVar(&o.cluster, "cluster", os.Getenv("K12R_CLUSTER"),
		"Name of this cluster's Cluster object (env K12R_CLUSTER)")
	f.StringVar(&o.tokenFile, "token-file", "", "File holding the agent token (default: env K12R_AGENT_TOKEN)")
	f.StringVar(&o.caFile, "ca-file", "/etc/k12r/ca.crt", "PEM file with the k12r CA certificate")
	f.StringVar(&o.serverName, "server-name", "", "Override the TLS server name of the manager")
	gfs := flag.NewFlagSet("zap", flag.ExitOnError)
	o.zap.BindFlags(gfs)
	f.AddGoFlagSet(gfs)
	return cmd
}

func readToken(file string) (string, error) {
	if file == "" {
		if t := os.Getenv("K12R_AGENT_TOKEN"); t != "" {
			return t, nil
		}
		return "", errors.New("agent token missing: set --token-file or K12R_AGENT_TOKEN")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

func runAgent(o agentOptions) error {
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&o.zap)))
	log := ctrl.Log.WithName("agent")
	ctx := ctrl.SetupSignalHandler()

	if o.managerAddress == "" || o.cluster == "" {
		return errors.New("--manager-address and --cluster are required")
	}
	token, err := readToken(o.tokenFile)
	if err != nil {
		return err
	}
	caPEM, err := os.ReadFile(o.caFile)
	if err != nil {
		return fmt.Errorf("read CA file: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("no certificates found in %s", o.caFile)
	}

	cfg := ctrl.GetConfigOrDie()
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create kubernetes client: %w", err)
	}
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return fmt.Errorf("create discovery client: %w", err)
	}
	info := func(context.Context) (agentapi.Info, error) {
		v, err := dc.ServerVersion()
		if err != nil {
			return agentapi.Info{}, fmt.Errorf("read server version: %w", err)
		}
		return agentapi.Info{KubernetesVersion: v.GitVersion, AgentVersion: version}, nil
	}
	kubeProxy, err := agent.NewKubeProxy(cfg)
	if err != nil {
		return fmt.Errorf("create kube proxy: %w", err)
	}
	handler := agent.NewHandler(&agent.Applier{Client: c, FieldOwner: "k12r-agent"}, info, agent.WithKubeProxy(kubeProxy))

	log.Info("starting agent", "cluster", o.cluster, "manager", o.managerAddress, "version", version)
	return tunnel.Serve(logr.NewContext(ctx, log), tunnel.ClientConfig{
		Address: o.managerAddress,
		Cluster: o.cluster,
		Token:   token,
		TLS:     &tls.Config{RootCAs: roots, ServerName: o.serverName, MinVersion: tls.VersionTLS13},
	}, handler)
}
