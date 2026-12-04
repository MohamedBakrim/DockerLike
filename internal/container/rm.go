package container

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// Rm tears down a container's host-side resources and removes its state
// dir. Refuses to act on a running container unless force is set.
func Rm(id string, force bool) error {
	if _, err := os.Stat(StateDir(id)); os.IsNotExist(err) {
		return fmt.Errorf("container %s not found", id)
	}
	s, err := ReadState(id)
	if err != nil {
		return err
	}

	if IsAlive(s.PID) {
		if !force {
			return fmt.Errorf("container %s is running (pid %d); use --force or kill it first", id, s.PID)
		}
		// Best-effort kill of the wrapper as a fallback when the cgroup
		// leaf is already gone; teardownHost kills the full tree with
		// cgroup.kill.
		if err := exec.Command("kill", "-KILL", fmt.Sprintf("%d", s.PID)).Run(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: kill %d: %v\n", s.PID, err)
		}
	}

	if err := teardownHost(s); err != nil {
		return fmt.Errorf("teardown host: %w", err)
	}
	if err := DeleteState(id); err != nil {
		return fmt.Errorf("delete state: %w", err)
	}
	return nil
}

func teardownHost(s State) error {
	// Order mirrors setup in reverse: cgroup, netns (removing the netns
	// takes the veth peer with it), veth host side, iptables. Errors are
	// reported but do not abort — cleanup should be idempotent and
	// best-effort, since a partially-created container is common.
	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if s.Cgroup != "" {
		note(killCgroup(s.Cgroup))
		note(os.RemoveAll(s.Cgroup))
	}
	note(runQuiet("ip", "netns", "del", s.Netns))
	if s.HostVeth != "" {
		note(runQuiet("ip", "link", "del", s.HostVeth))
	}
	removeIptablesForContainer(s)

	return firstErr
}

func runQuiet(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
			// iproute2 returns 1 for "does not exist", which is fine for cleanup.
			return nil
		}
	}
	return err
}

func removeIptablesForContainer(s State) {
	// Rules were added with -m comment --comment m3alem:<netns>, so we can
	// remove exactly ours without touching unrelated rules. iptables -D
	// matches the full rule spec, so the -i/-o fields must mirror -A.
	hostIface, err := defaultHostIface()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: iptables cleanup skipped: %v\n", err)
		return
	}
	comment := "m3alem:" + s.Netns
	runQuiet("iptables", "-t", "nat", "-D", "POSTROUTING",
		"-s", s.ContIP+"/32", "-o", hostIface, "-m", "comment", "--comment", comment,
		"-j", "MASQUERADE")
	runQuiet("iptables", "-D", "FORWARD",
		"-i", s.HostVeth, "-o", hostIface, "-m", "comment", "--comment", comment,
		"-j", "ACCEPT")
	runQuiet("iptables", "-D", "FORWARD",
		"-i", hostIface, "-o", s.HostVeth, "-m", "comment", "--comment", comment,
		"-m", "state", "--state", "RELATED,ESTABLISHED", "-j", "ACCEPT")
}

// Ensure imported errors package is used (guard against future refactor).
var _ = errors.New
