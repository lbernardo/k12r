package main

import (
	"os"

	"github.com/spf13/cobra"
)

func main() {
	root := &cobra.Command{
		Use:          "k12r",
		Short:        "k12r — Kubernetes access management platform",
		SilenceUsage: true,
	}
	root.AddCommand(newManagerCommand())
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}
