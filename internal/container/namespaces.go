package container

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// reexecInNamespaces spawns the current binary inside the configured netns
// and namespaces, handing off to the `init` subcommand. It returns the
// started process without waiting: the caller records state first so a
// long-running container is visible to ps and manageable by rm.
func reexecInNamespaces(cfg Config) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate self: %w", err)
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
	if cfg.Overlay {
		cmd.Env = append(cmd.Env,
			"M3ALEM_OVERLAY=1",
			"M3ALEM_OVERLAY_DIR="+cfg.OverlayDir,
		)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ip netns exec: %w", err)
	}
	return cmd, nil
}

// waitInNamespaces waits for the wrapper started by reexecInNamespaces and
// reports a non-zero container exit as an error.
func waitInNamespaces(cmd *exec.Cmd) error {
	err := cmd.Wait()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Exited() {
				return fmt.Errorf("container exited with %d", ws.ExitStatus())
			}
		}
		return err
	}
	return nil
}

// Init runs as PID 1 inside the new namespaces. It builds the container
// filesystem view, pivot_roots into it, sets the hostname, and execs the
// user command.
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

	// With overlay enabled, the merged mount is already a mount point and
	// becomes the new root directly. Without it, make the rootfs a mount
	// point so pivot_root can use it.
	if os.Getenv("M3ALEM_OVERLAY") == "1" {
		merged, err := mountOverlay(rootfs)
		if err != nil {
			return err
		}
		rootfs = merged
	} else {
		if err := unix.Mount(rootfs, rootfs, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s on itself: %w", rootfs, err)
		}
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

// mountOverlay mounts an overlayfs with the container rootfs as the read-only
// lower layer and a per-container upper/work pair. The upper and work dirs
// live under the container state directory (on /run) so rm removes them along
// with the rest of the state. Returns the merged mountpoint to pivot into.
func mountOverlay(lower string) (string, error) {
	dir := os.Getenv("M3ALEM_OVERLAY_DIR")
	if dir == "" {
		return "", fmt.Errorf("init: M3ALEM_OVERLAY_DIR not set")
	}

	upper := filepath.Join(dir, "upper")
	work := filepath.Join(dir, "work")
	merged := filepath.Join(dir, "merged")
	for _, d := range []string{upper, work, merged} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", fmt.Errorf("create overlay dir %s: %w", d, err)
		}
	}

	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, work)
	if err := unix.Mount("overlay", merged, "overlay", 0, opts); err != nil {
		return "", fmt.Errorf("mount overlay (lower=%s, upper=%s): %w", lower, upper, err)
	}
	return merged, nil
}
