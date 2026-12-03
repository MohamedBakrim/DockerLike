package container

import (
	"fmt"
	"os"
	"strconv"
)

func setupCgroup(cfg Config) error {
	if err := os.MkdirAll(cfg.Cgroup, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", cfg.Cgroup, err)
	}

	procs := cfg.Cgroup + "/cgroup.procs"
	if _, err := os.Stat(procs); err != nil {
		return fmt.Errorf("cgroup.procs missing at %s (controllers not delegated?): %w", procs, err)
	}

	cpuMax := fmt.Sprintf("%d %d", int(cfg.CPU*100000), 100000)
	if err := writeFile(cfg.Cgroup+"/cpu.max", cpuMax); err != nil {
		return err
	}

	memMax := strconv.Itoa(cfg.Memory * 1024 * 1024)
	if err := writeFile(cfg.Cgroup+"/memory.max", memMax); err != nil {
		return err
	}

	if err := writeFile(cfg.Cgroup+"/pids.max", strconv.Itoa(cfg.Pids)); err != nil {
		return err
	}

	if err := writeFile(procs, strconv.Itoa(os.Getpid())); err != nil {
		return err
	}
	return nil
}

func writeFile(path, content string) error {
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s=%q: %w", path, content, err)
	}
	return nil
}