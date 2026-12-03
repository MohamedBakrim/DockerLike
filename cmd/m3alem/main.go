package main

import (
	"fmt"
	"os"

	"github.com/MohamedBakrim/DockerLike/internal/container"

)

func usage() {
	fmt.Fprintf(os.Stderr, `m3alem - a tiny container runtime

Usage:
  m3alem run [--cpu PCT] [--mem MiB] [--pids N] -- CMD [ARGS...]
  m3alem help

Flags for run:
  --cpu   CPU quota as a fraction (default 0.1 = 10%%)
  --mem   memory limit in MiB (default 128)
  --pids  max number of PIDs (default 16)
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "run":
		if err := container.Run(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "m3alem: %v\n", err)
			os.Exit(1)
		}
	case "init":
		// Invoked internally by reexecInNamespaces after namespaces are set up.
		args := os.Args[2:]
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if err := container.Init(args); err != nil {
			fmt.Fprintf(os.Stderr, "m3alem init: %v\n", err)
			os.Exit(1)
		}
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "m3alem: unknown subcommand %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}
