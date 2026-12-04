package container

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// reexecInNamespaces spawns the current binary inside the configured netns
// and namespaces, handing off to the `init` subcommand. Using ip netns exec
// as a helper is pragmatic for v1; a future phase replaces it with netlink +
// setns(2) so we depend on nothing outside the Go runtime.
func reexecInNamespaces(cfg Config) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("locate self: %w", err)
	}

	args := []string{
		"netns", "exec", cfg.Netns,
		"unshare", "--pid", "--uts", "--mount", "--ipc", "--fork", "--mount-proc",
		self, "init", "--",
	}
	args = append(args, cfg.Command...)

	cmd := exec.Command("ip", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"M3ALEM_ROOTFS="+cfg.Rootfs,
		"M3ALEM_NETNS="+cfg.Netns,
	)

	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start ip netns exec: %w", err)
	}
	pid := cmd.Process.Pid

	err = cmd.Wait()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Exited() {
				return pid, fmt.Errorf("container exited with %d", ws.ExitStatus())
			}
		}
		return pid, err
	}
	return pid, nil
}
