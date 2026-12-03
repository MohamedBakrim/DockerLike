package container

import(
	"errors"
	"flag"
	"fmt"
	"os"
)

const (
	defaultRootfs = "/home/idk/mycontainer/rootfs"
	defaultCgroup = "/sys/fs/cgroup/user.slice/user-1000.slice/m3alem"
	defaultNetns  = "m3alem-ns"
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

	cfg := Config{
		Rootfs:  defaultRootfs,
		Cgroup:  defaultCgroup,
		Netns:   defaultNetns,
		CPU:     *cpu,
		Memory:  *mem,
		Pids:    *pids,
		Command: cmd,
	}

	// Order is load-bearing. ip netns exec remounts /sys, hiding
	// /sys/fs/cgroup; the cgroup write must happen before we enter the
	// netns. The child processes inherit cgroup membership, so no second
	// write is needed after reexec.
	if err := setupCgroup(cfg); err != nil {
		return fmt.Errorf("setup cgroup: %w", err)
	}
	if err := reexecInNamespaces(cfg); err != nil {
		return fmt.Errorf("reexec in namespaces: %w", err)
	}
	return nil
}