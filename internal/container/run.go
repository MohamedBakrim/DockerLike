package container

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

const defaultCgroupRoot = "/sys/fs/cgroup/user.slice"

type Config struct {
	Rootfs     string
	Cgroup     string
	Netns      string
	CPU        float64
	Memory     int
	Pids       int
	Command    []string
	Overlay    bool
	OverlayDir string
}

// detectedRootfs picks a default container root filesystem. sudo resets HOME
// to /root, so SUDO_USER is used to recover the invoking user's home and keep
// `sudo m3alem run` pointed at their rootfs. M3ALEM_ROOTFS always wins.
func detectedRootfs() string {
	if p := os.Getenv("M3ALEM_ROOTFS"); p != "" {
		return p
	}

	home := os.Getenv("HOME")
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil && u.HomeDir != "" {
			home = u.HomeDir
		}
	}
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	if home == "" {
		home = "/root"
	}
	return filepath.Join(home, "rootfs")
}

// cgroupParent returns the delegated systemd user slice for the invoking
// user. sudo runs the process as root while the controllers stay delegated to
// the user that invoked it, so SUDO_UID is preferred over the current UID.
func cgroupParent() string {
	uid := os.Getuid()
	if s := os.Getenv("SUDO_UID"); s != "" {
		if v, err := strconv.Atoi(s); err == nil {
			uid = v
		}
	}
	return fmt.Sprintf("%s/user-%d.slice", defaultCgroupRoot, uid)
}

func Run(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("run requires root: use sudo")
	}

	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cpu := fs.Float64("cpu", 0.1, "CPU quota as a fraction of one CPU")
	mem := fs.Int("mem", 128, "memory limit in MiB")
	pids := fs.Int("pids", 16, "max number of PIDs")
	rootfs := fs.String("rootfs", detectedRootfs(), "path to the container root filesystem")
	overlay := fs.Bool("overlay", false, "mount an overlayfs writable layer over the rootfs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmd := fs.Args()
	if len(cmd) == 0 {
		return errors.New("no command given: m3alem run -- CMD [ARGS...]")
	}

	// Validate before creating any host resources so a bad path leaks nothing.
	if err := validateRootfs(*rootfs); err != nil {
		return err
	}

	id, err := NewID()
	if err != nil {
		return err
	}

	cfg := Config{
		Rootfs:  *rootfs,
		Cgroup:  cgroupParent() + "/m3alem-" + id,
		Netns:   "m3alem-" + id,
		CPU:     *cpu,
		Memory:  *mem,
		Pids:    *pids,
		Command: cmd,
		Overlay: *overlay,
	}
	// Keep the writable layer with the rest of the container state so rm
	// removes it in one go. These directories are created by init.
	if cfg.Overlay {
		cfg.OverlayDir = filepath.Join(StateDir(id), "overlay")
	}

	// Host resources first (including the cgroup join — see host.go), so
	// teardown always has a complete picture even if reexec fails.
	if err := setupHost(cfg); err != nil {
		_ = teardownHost(ConfigToState(cfg, id, 0, cmd))
		_ = DeleteState(id)
		return fmt.Errorf("host setup: %w", err)
	}

	proc, err := reexecInNamespaces(cfg)
	if err != nil {
		_ = teardownHost(ConfigToState(cfg, id, 0, cmd))
		_ = DeleteState(id)
		return fmt.Errorf("start container: %w", err)
	}

	// Record state as soon as the wrapper is alive. Waiting first would make
	// a running container invisible to ps and unmanageable by rm.
	pid := proc.Process.Pid
	state := ConfigToState(cfg, id, pid, cmd)
	state.StartedAt = timeNow()
	if err := WriteState(state); err != nil {
		fmt.Fprintf(os.Stderr, "warning: write state: %v\n", err)
	}

	runErr := waitInNamespaces(proc)
	fmt.Println(id)

	return runErr
}

func validateRootfs(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("rootfs %q not found: pass --rootfs PATH or set M3ALEM_ROOTFS (create one with debootstrap)", path)
		}
		return fmt.Errorf("stat rootfs %q: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("rootfs %q is not a directory", path)
	}
	return nil
}
