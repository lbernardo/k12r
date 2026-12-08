package main

import (
	"os"

	"github.com/spf13/cobra"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	root := &cobra.Command{
		Use:          "k12r",
		Short:        "k12r — Kubernetes access management platform",
		SilenceUsage: true,
		Version:      version,
	}
	root.AddCommand(newManagerCommand(), newAgentCommand())
	root.AddCommand(cliCommands()...)
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}
