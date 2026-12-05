package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/MedBak/m3alem/internal/container"
)

func usage() {
	fmt.Fprintf(os.Stderr, `m3alem - a tiny container runtime

Usage:
  m3alem run [--cpu PCT] [--mem MiB] [--pids N] [--rootfs PATH] [--overlay] -- CMD [ARGS...]
  m3alem ps
  m3alem rm [--force] ID
  m3alem help

Flags for run:
  --cpu    CPU quota as a fraction (default 0.1 = 10%%)
  --mem    memory limit in MiB (default 128)
  --pids   max number of PIDs (default 16)
  --rootfs container root filesystem (default: $HOME/rootfs;
           set M3ALEM_ROOTFS to override)
  --overlay mount an overlayfs writable layer over the rootfs; the base
            rootfs stays read-only and the layer is removed by rm

Flags for rm:
  --force kill the container if still running before cleanup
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
		// Internal: invoked by reexecInNamespaces after namespaces are set up.
		args := os.Args[2:]
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if err := container.Init(args); err != nil {
			fmt.Fprintf(os.Stderr, "m3alem init: %v\n", err)
			os.Exit(1)
		}

	case "ps":
		if err := container.Ps(); err != nil {
			fmt.Fprintf(os.Stderr, "m3alem ps: %v\n", err)
			os.Exit(1)
		}

	case "rm":
		fs := flag.NewFlagSet("rm", flag.ContinueOnError)
		force := fs.Bool("force", false, "kill running container before cleanup")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		rest := fs.Args()
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "m3alem rm: exactly one container ID required")
			os.Exit(2)
		}
		if err := container.Rm(rest[0], *force); err != nil {
			fmt.Fprintf(os.Stderr, "m3alem rm: %v\n", err)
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
