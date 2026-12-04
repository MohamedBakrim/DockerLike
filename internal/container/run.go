package container

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

const (
	defaultRootfs = "/home/idk/rootfs"
	cgroupParent  = "/sys/fs/cgroup/user.slice/user-1000.slice"
)

type Config struct {
	Rootfs  string
	Cgroup  string
	Netns   string
	CPU     float64
	Memory  int
	Pids    int
	Command []string
}

func Run(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("run requires root: use sudo")
	}

	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cpu := fs.Float64("cpu", 0.1, "CPU quota as a fraction of one CPU")
	mem := fs.Int("mem", 128, "memory limit in MiB")
	pids := fs.Int("pids", 16, "max number of PIDs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmd := fs.Args()
	if len(cmd) == 0 {
		return errors.New("no command given: m3alem run -- CMD [ARGS...]")
	}

	id, err := NewID()
	if err != nil {
		return err
	}

	cfg := Config{
		Rootfs:  defaultRootfs,
		Cgroup:  cgroupParent + "/m3alem-" + id,
		Netns:   "m3alem-" + id,
		CPU:     *cpu,
		Memory:  *mem,
		Pids:    *pids,
		Command: cmd,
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
