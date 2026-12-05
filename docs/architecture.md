# Architecture

This document walks through what `m3alem run` actually does. It is meant to be
read alongside the source in `internal/container/`.

## Lifecycle at a glance

```
main.go
  └─ container.Run(args)
       │
       ├─ 1. parse flags, resolve rootfs, validate it
       ├─ 2. generate a 12-hex container ID
       ├─ 3. setupHost(cfg)                  host resources
       │     ├─ setupCgroup(cfg)
       │     ├─ ip netns add  m3alem-<id>
       │     ├─ veth pair + addresses + routes
       │     └─ iptables NAT + FORWARD rules
       ├─ 4. reexecInNamespaces(cfg)          start the isolated process
       │     └─ ip netns exec m3alem-<id> \
       │          unshare --pid --uts --mount --ipc --fork --mount-proc \
       │          m3alem init -- CMD...
       ├─ 5. write state to /run/m3alem/<id>
       └─ 6. wait, print the ID, return the exit status
```

Inside the new namespaces, `m3alem init` runs as PID 1 and:

1. makes `/` recursively private (`MS_REC|MS_PRIVATE`),
2. (with `--overlay`) mounts an overlayfs over the rootfs; otherwise
   bind-mounts the rootfs onto itself,
3. mounts `proc`, `sysfs` and bind-mounts `/dev`,
4. `chdir`s into the rootfs (the overlay's merged mount when enabled),
5. creates `old_root`, calls `pivot_root(".", "old_root")`, unmounts it
   lazily and removes it,
6. sets the hostname to `m3alem`,
7. `exec`s the requested command, which inherits PID 1.

## Why each step exists

### cgroup join before entering the namespaces

`setupCgroup` creates the leaf, writes the limits **and writes the current PID
into `cgroup.procs`**. This has to happen before `ip netns exec`, because that
command remounts `/sys`, which hides `/sys/fs/cgroup`. Joining first means all
children inherit the cgroup.

### veth names are truncated

Linux interface names are limited to 15 characters (`IFNAMSIZ - 1`). The netns
name is `m3alem-` + a 12-hex ID (19 chars), too long to reuse. m3alem uses the
last 6 hex characters:

- host side: `veth-xxxxxx` (11 chars)
- container side: `vethc-xxxxxx` (12 chars)

### `old_root` is recreated on every run

`pivot_root` requires a directory inside the new root to hold the old root.
It is removed after a successful pivot, so `init` recreates it each time.
Forgetting this produces `pivot_root: ENOENT` on the second run.

### Teardown uses `cgroup.kill`

Killing the `ip netns exec` wrapper is not enough: the container's PID 1 and
its children can survive and keep the cgroup populated, making the leaf
impossible to remove. `cgroup.kill` (cgroup v2) kills the whole subtree, and
`teardownHost` waits for `cgroup.procs` to drain before removing the leaf.

### State lives in `/run`

`/run` is a tmpfs. Container state (netns, veth, cgroup, iptables) does not
survive a reboot, so keeping state there avoids stale entries that point at
resources the kernel already destroyed.

## Overlay filesystem

With `--overlay`, `init` mounts:

```
overlay on <state>/overlay/merged type overlay
  (rw, lowerdir=<rootfs>,
       upperdir=<state>/overlay/upper,
       workdir=<state>/overlay/work)
```

The base rootfs is the read-only lower layer. Writes (including `old_root`
during the pivot) go to the upper layer, and the merged mount becomes the new
root. The base rootfs is never modified.

The mount is created inside the container's mount namespace, so it disappears
when the container exits. The upper and work directories remain under the
state directory until `rm` deletes the container state. Because that directory
is on `/run` (tmpfs), the writable layer is ephemeral and memory-backed.

Without `--overlay`, `init` bind-mounts the rootfs onto itself and pivot_roots
directly into it, so writes land in the rootfs.

## Resource naming

| Resource | Name / value |
| --- | --- |
| Container ID | 12 random hex chars |
| State dir | `/run/m3alem/<id>/` |
| overlay layer | `/run/m3alem/<id>/overlay/{upper,work,merged}` |
| cgroup parent | `/sys/fs/cgroup/user.slice/user-<uid>.slice` |
| cgroup leaf | `<parent>/m3alem-<id>` |
| netns | `m3alem-<id>` |
| host veth | `veth-<last6>` |
| container veth | `vethc-<last6>` |
| host IP | `10.200.1.1/24` (shared across containers) |
| container IP | `10.200.1.(100 + hash(netns) % 100)` |
| iptables comment | `m3alem:m3alem-<id>` |

## cgroups v2

The runtime writes standard cgroup v2 interface files:

| File | Value |
| --- | --- |
| `cpu.max` | `int(cpu * 100000) 100000` |
| `memory.max` | `memMiB * 1024 * 1024` |
| `pids.max` | `pids` |
| `cgroup.procs` | the runtime PID (children inherit) |
| `cgroup.kill` | `1` on teardown |

The parent slice is derived from `SUDO_UID` when running under `sudo`,
otherwise from the current UID. Controllers must be delegated to
`user.slice/user-<uid>.slice`; otherwise creating the leaf fails with
`cgroup.procs missing`.

## Networking

Each container gets its own network namespace with:

- a veth pair (`veth-*` on the host, `vethc-*` inside the namespace),
- the container address `10.200.1.x/24`,
- a default route via `10.200.1.1`,
- host-side `MASQUERADE` for the container's `/32`,
- `FORWARD` rules in both directions.

All rules are tagged with `-m comment --comment m3alem:<netns>`, which lets
`rm` delete exactly the rules belonging to that container without touching
unrelated firewall configuration.

## State and lifecycle

`state.go` stores one JSON document per container:

```json
{
  "id": "9f3c1a7b2e04",
  "rootfs": "/home/user/rootfs",
  "netns": "m3alem-9f3c1a7b2e04",
  "cgroup": "/sys/fs/cgroup/.../m3alem-9f3c1a7b2e04",
  "host_veth": "veth-7b2e04",
  "cont_veth": "vethc-7b2e04",
  "host_ip": "10.200.1.1",
  "cont_ip": "10.200.1.1xx",
  "command": ["/bin/bash"],
  "pid": 12345,
  "started_at": "2026-01-01T00:00:00Z"
}
```

`ps` reads all state directories and probes `pid` with signal 0 to report
`running` or `stopped`. `rm` reads the same document to find and remove the
host resources in reverse setup order. When `--overlay` was used, the writable
layer lives at `<state dir>/overlay/` and is removed together with the state
directory.

## Security model

There is none. m3alem deliberately omits the parts of a real runtime that
provide defense in depth:

- no user namespaces (container root is host root),
- no seccomp filters,
- no capability bounding/dropping,
- no LSM (AppArmor/SELinux) integration,
- no read-only rootfs enforcement (the overlay lower layer is read-only, but
  the merged root is writable).

Treat it as an educational tool and run it only in a disposable VM or WSL2.
