package container

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// StateRoot is where per-container state lives. /run is tmpfs, so state
// does not survive a host reboot — which matches the reality that the
// netns, veth, and cgroup leaf are also gone after a reboot.
const StateRoot = "/run/m3alem"

type State struct {
	ID        string    `json:"id"`
	Rootfs    string    `json:"rootfs"`
	Netns     string    `json:"netns"`
	Cgroup    string    `json:"cgroup"`
	HostVeth  string    `json:"host_veth"`
	ContVeth  string    `json:"cont_veth"`
	HostIP    string    `json:"host_ip"`
	ContIP    string    `json:"cont_ip"`
	Command   []string  `json:"command"`
	PID       int       `json:"pid"` // PID of the ip netns exec wrapper, i.e. the host-visible parent
	StartedAt time.Time `json:"started_at"`
}

func NewID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func StateDir(id string) string {
	return filepath.Join(StateRoot, id)
}

func WriteState(s State) error {
	dir := StateDir(s.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o644); err != nil {
		return fmt.Errorf("write config.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pid"), []byte(fmt.Sprintf("%d\n", s.PID)), 0o644); err != nil {
		return fmt.Errorf("write pid: %w", err)
	}
	return nil
}

func ReadState(id string) (State, error) {
	var s State
	path := filepath.Join(StateDir(id), "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return s, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("parse %s: %w", path, err)
	}
	return s, nil
}

func ListStates() ([]State, error) {
	entries, err := os.ReadDir(StateRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", StateRoot, err)
	}
	var out []State
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		s, err := ReadState(e.Name())
		if err != nil {
			// Skip corrupt/partial state rather than fail the whole listing.
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func DeleteState(id string) error {
	dir := StateDir(id)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}
	return nil
}

// IsAlive reports whether the process identified by pid is still running.
// Signal 0 does no delivery, only permission/existence checking. ESRCH
// means "no such process", which is what we want for a liveness probe.
func IsAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	if err == syscall.ESRCH {
		return false
	}
	// EPERM means the process exists but we can't signal it — treat as alive.
	return true
}
