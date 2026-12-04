package container

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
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

// killCgroup sends SIGKILL to every process in the leaf and waits for the
// kernel to release them. Killing only the ip netns exec wrapper leaves the
// container init and its children alive, which keeps the cgroup non-empty
// and makes the leaf impossible to rmdir.
func killCgroup(cgroup string) error {
	if cgroup == "" {
		return nil
	}
	if _, err := os.Stat(cgroup); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", cgroup, err)
	}

	killPath := cgroup + "/cgroup.kill"
	if err := os.WriteFile(killPath, []byte("1"), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", killPath, err)
	}

	procs := cgroup + "/cgroup.procs"
	for i := 0; i < 200; i++ {
		data, err := os.ReadFile(procs)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("read %s: %w", procs, err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("cgroup %s still has processes after kill", cgroup)
}
