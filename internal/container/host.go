package container

import (
	"fmt"
	"os/exec"
	"time"
)

// Linux caps interface names at 15 chars (IFNAMSIZ-1). Our netns name is
// "m3alem-" + 12-hex-id (19 chars) — too long. Truncate to the last 6 hex
// chars: "veth-" (5) + 6 = 11 chars, "vethc-" (6) + 6 = 12 chars. Both safe.
func ifaceID(netns string) string {
	if len(netns) >= 6 {
		return netns[len(netns)-6:]
	}
	return netns
}

func hostVethName(netns string) string { return "veth-" + ifaceID(netns) }
func contVethName(netns string) string { return "vethc-" + ifaceID(netns) }

// setupHost creates the per-container host resources: cgroup leaf, netns,
// veth pair, and iptables rules. All resources are named after the container
// ID so teardown can find them without guessing.
func setupHost(cfg Config) error {
	// cgroup leaf. Create, apply limits, and join. The join MUST happen
	// here, before reexecInNamespaces: ip netns exec remounts /sys and
	// hides /sys/fs/cgroup, so a write after that point cannot reach it.
	if err := setupCgroup(cfg); err != nil {
		return err
	}

	// netns
	if err := mustRun("ip", "netns", "add", cfg.Netns); err != nil {
		return fmt.Errorf("create netns %s: %w", cfg.Netns, err)
	}

	// veth pair, host side up, container side into the netns.
	// Names are shortened to fit the 15-char Linux ifname limit.
	hostVeth := hostVethName(cfg.Netns)
	contVeth := contVethName(cfg.Netns)

	if err := mustRun("ip", "link", "add", hostVeth, "type", "veth", "peer", "name", contVeth); err != nil {
		return fmt.Errorf("create veth pair: %w", err)
	}
	if err := mustRun("ip", "link", "set", contVeth, "netns", cfg.Netns); err != nil {
		return fmt.Errorf("move %s to netns %s: %w", contVeth, cfg.Netns, err)
	}

	// host side: 10.200.1.1/24 (all containers share the same host IP on
	// distinct veths; they get distinct container IPs derived from the ID)
	hostIP := "10.200.1.1"
	contIP := "10.200.1." + fmt.Sprint(100+hashID(cfg.Netns)%100)

	if err := mustRun("ip", "addr", "add", hostIP+"/24", "dev", hostVeth); err != nil {
		return fmt.Errorf("addr %s on %s: %w", hostIP, hostVeth, err)
	}
	if err := mustRun("ip", "link", "set", hostVeth, "up"); err != nil {
		return fmt.Errorf("up %s: %w", hostVeth, err)
	}

	if err := mustRun("ip", "netns", "exec", cfg.Netns,
		"ip", "addr", "add", contIP+"/24", "dev", contVeth); err != nil {
		return fmt.Errorf("addr %s on %s: %w", contIP, contVeth, err)
	}
	if err := mustRun("ip", "netns", "exec", cfg.Netns, "ip", "link", "set", contVeth, "up"); err != nil {
		return fmt.Errorf("up %s: %w", contVeth, err)
	}
	if err := mustRun("ip", "netns", "exec", cfg.Netns, "ip", "link", "set", "lo", "up"); err != nil {
		return fmt.Errorf("up lo in netns: %w", err)
	}
	if err := mustRun("ip", "netns", "exec", cfg.Netns,
		"ip", "route", "add", "default", "via", hostIP); err != nil {
		return fmt.Errorf("default route in netns: %w", err)
	}

	// forwarding + NAT, scoped per container so rm can remove exactly ours.
	// -m comment --comment m3alem:<id> is the marker.
	if err := mustRun("sysctl", "-qw", "net.ipv4.ip_forward=1"); err != nil {
		return fmt.Errorf("enable ip_forward: %w", err)
	}
	hostIface, err := defaultHostIface()
	if err != nil {
		return err
	}
	comment := "m3alem:" + cfg.Netns
	if err := mustRun("iptables", "-t", "nat", "-A", "POSTROUTING",
		"-s", contIP+"/32", "-o", hostIface, "-m", "comment", "--comment", comment,
		"-j", "MASQUERADE"); err != nil {
		return fmt.Errorf("masquerade rule: %w", err)
	}
	if err := mustRun("iptables", "-A", "FORWARD",
		"-i", hostVeth, "-o", hostIface, "-m", "comment", "--comment", comment,
		"-j", "ACCEPT"); err != nil {
		return fmt.Errorf("forward out rule: %w", err)
	}
	if err := mustRun("iptables", "-A", "FORWARD",
		"-i", hostIface, "-o", hostVeth, "-m", "comment", "--comment", comment,
		"-m", "state", "--state", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
		return fmt.Errorf("forward in rule: %w", err)
	}

	return nil
}

func ConfigToState(cfg Config, id string, pid int, cmd []string) State {
	return State{
		ID:       id,
		Rootfs:   cfg.Rootfs,
		Netns:    cfg.Netns,
		Cgroup:   cfg.Cgroup,
		HostVeth: hostVethName(cfg.Netns),
		ContVeth: contVethName(cfg.Netns),
		HostIP:   "10.200.1.1",
		ContIP:   "10.200.1." + fmt.Sprint(100+hashID(cfg.Netns)%100),
		Command:  cmd,
		PID:      pid,
	}
}

func timeNow() time.Time { return time.Now() }

func mustRun(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %w: %s", name, args, err, string(out))
	}
	return nil
}

func defaultHostIface() (string, error) {
	cmd := exec.Command("ip", "route", "get", "8.8.8.8")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ip route get 8.8.8.8: %w", err)
	}
	fields := splitFields(string(out))
	for i, f := range fields {
		if f == "dev" && i+1 < len(fields) {
			return fields[i+1], nil
		}
	}
	return "", fmt.Errorf("no dev in route output: %q", string(out))
}

func splitFields(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
		} else {
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func hashID(s string) int {
	h := 0
	for _, c := range s {
		h = (h*31 + int(c)) & 0x7fffffff
	}
	return h
}
