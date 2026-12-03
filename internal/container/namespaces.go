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
func reexecInNamespaces(cfg Config) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate self: %w", err)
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

	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Exited() {
				os.Exit(ws.ExitStatus())
			}
		}
		return err
	}
	return nil
}

// Init runs as PID 1 inside the new namespaces. It builds the container
// filesystem view (mount propagation, bind rootfs, proc, sysfs, /dev),
// pivot_roots into it, sets the hostname, and execs the user command.
func Init(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("init: no command to exec")
	}

	rootfs := os.Getenv("M3ALEM_ROOTFS")
	if rootfs == "" {
		return fmt.Errorf("init: M3ALEM_ROOTFS not set")
	}

	// Stop mount events from leaking between host and container.
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make-rprivate /: %w", err)
	}

	if err := unix.Mount(rootfs, rootfs, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return fmt.Errorf("bind %s on itself: %w", rootfs, err)
	}

	if err := unix.Mount("proc", rootfs+"/proc", "proc", 0, ""); err != nil {
		return fmt.Errorf("mount proc at %s/proc: %w", rootfs, err)
	}
	if err := unix.Mount("sysfs", rootfs+"/sys", "sysfs", 0, ""); err != nil {
		return fmt.Errorf("mount sysfs at %s/sys: %w", rootfs, err)
	}
	if err := unix.Mount("/dev", rootfs+"/dev", "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return fmt.Errorf("bind /dev into %s/dev: %w", rootfs, err)
	}

	if err := os.Chdir(rootfs); err != nil {
		return fmt.Errorf("chdir %s: %w", rootfs, err)
	}
	// old_root is removed on every successful exit, so it must be recreated
	// each run. Forgetting this gives pivot_root ENOENT on the second run.
	if err := os.MkdirAll("old_root", 0o755); err != nil {
		return fmt.Errorf("mkdir old_root: %w", err)
	}
	if err := unix.PivotRoot(".", "old_root"); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}
	// MNT_DETACH (lazy) matches runc; a plain unmount can EBUSY because the
	// old root still has references from the previous mount namespace.
	if err := unix.Unmount("/old_root", unix.MNT_DETACH); err != nil {
		return fmt.Errorf("unmount /old_root: %w", err)
	}
	if err := os.Remove("/old_root"); err != nil {
		return fmt.Errorf("remove /old_root: %w", err)
	}

	if err := syscall.Sethostname([]byte("m3alem")); err != nil {
		return fmt.Errorf("sethostname: %w", err)
	}

	return syscall.Exec(args[0], args, os.Environ())
}