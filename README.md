# m3alem

**A tiny container runtime written in Go.** m3alem builds on the same Linux
primitives as Docker and runc — namespaces, cgroups v2, `pivot_root`, veth
pairs and iptables NAT — in a few hundred lines you can read in one sitting.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Platform](https://img.shields.io/badge/platform-Linux-lightgrey)
![Status](https://img.shields.io/badge/status-learning%20project-orange)

> **Why "m3alem"?** In Moroccan Arabic, *m3alem* (معلم) is the craftsman or
> handyman you call when something breaks — the TV, a light bulb, a door. The
> name fits: this is a small, hands-on tool that builds and fixes containers
> from scratch instead of hiding the machinery behind a giant daemon.

---

## Contents

- [What it is](#what-it-is)
- [Features](#features)
- [How it works](#how-it-works)
- [Requirements](#requirements)
- [Quick start](#quick-start)
- [Usage](#usage)
- [Overlay filesystem](#overlay-filesystem)
- [Verify it works](#verify-it-works)
- [Configuration](#configuration)
- [Repository layout](#repository-layout)
- [Troubleshooting](#troubleshooting)
- [Limitations](#limitations)
- [Roadmap](#roadmap)
- [References](#references)

---

## What it is

m3alem is a **learning project**. It implements the core of a container
runtime — the part that actually isolates and limits a process — without
Docker, containerd or runc. You give it a root filesystem and a command; it
creates the isolation, joins the cgroup, sets up networking, `pivot_root`s
into the rootfs and execs your command as PID 1.

It is **not** a Docker replacement and is **not** production-ready. It has
no image registry, no user namespaces, no seccomp and no multi-layer images.
Run it in a disposable VM or WSL2.

## Features

- **PID, UTS, mount and IPC namespaces** via `unshare`
- **Network namespace** per container, plus a **veth pair** and **iptables NAT**
- **cgroups v2** limits for CPU, memory and PID count
- **`pivot_root`** into a real root filesystem (not just `chroot`)
- **Optional overlayfs** writable layer per container; the base rootfs stays
  read-only and the layer is removed by `rm`
- **Lifecycle commands**: `run`, `ps`, `rm` (with `--force`)
- **Persistent state** under `/run/m3alem` so `ps`/`rm` can find host resources
- **Portable paths**: rootfs auto-detection, `--rootfs` flag and `M3ALEM_ROOTFS`
- **Clean teardown**: cgroup leaf, netns, veth and iptables rules are removed
  by ID, using `cgroup.kill` for a reliable stop

## How it works

```
sudo m3alem run -- /bin/bash
        │
        ├─ setupHost()
        │    ├─ cgroup leaf   /sys/fs/cgroup/user.slice/user-<uid>.slice/m3alem-<id>
        │    ├─ netns         m3alem-<id>
        │    ├─ veth pair     veth-xxxxxx  <->  vethc-xxxxxx
        │    └─ iptables      MASQUERADE + FORWARD (tagged m3alem:<netns>)
        │
        └─ reexecInNamespaces()
             └─ ip netns exec m3alem-<id> \
                  unshare --pid --uts --mount --ipc --fork --mount-proc \
                    m3alem init -- /bin/bash
                      ├─ (optional) mount overlayfs over the rootfs
                      ├─ mount proc, sysfs and /dev into the rootfs
                      ├─ pivot_root into the rootfs
                      ├─ sethostname("m3alem")
                      └─ exec /bin/bash        (PID 1 inside the container)
```

For a deeper walkthrough, see [`docs/architecture.md`](docs/architecture.md).

## Requirements

| Requirement | Notes |
| --- | --- |
| Linux | Namespaces, cgroup v2 and `pivot_root` are Linux-only |
| root | `run`/`rm` need `CAP_SYS_ADMIN` + `CAP_NET_ADMIN` (`sudo`) |
| systemd + cgroup v2 | Controllers must be delegated under `user.slice/user-<uid>.slice` |
| `ip` (iproute2) | netns, veth, addresses, routes |
| `iptables` | NAT and forwarding rules |
| `unshare` (util-linux) | namespace creation |
| `sysctl` (procps) | enables `net.ipv4.ip_forward` |
| `debootstrap` (optional) | to create a root filesystem |

**WSL2 note:** enable systemd in the distro (`/etc/wsl.conf`:

```ini
[boot]
systemd=true
```

then `wsl --shutdown`). The runtime relies on cgroup v2, which WSL2 provides
when systemd is running.

## Quick start

### 1. Build

```bash
git clone https://github.com/MohamedBakrim/DockerLike.git
cd DockerLike
go build -o m3alem ./cmd/m3alem

# optional: put it on PATH
sudo install -m 0755 m3alem /usr/local/bin/m3alem
```

The examples below assume `m3alem` is on your `PATH`. If you skipped the
install step, run `./m3alem` instead.

### 2. Create a root filesystem

m3alem does not pull images; it runs against a rootfs you provide. A minimal
Ubuntu rootfs works well:

```bash
sudo apt update
sudo apt install -y debootstrap
sudo debootstrap --variant=minbase --include=iproute2,iputils-ping \
  noble "$HOME/rootfs" http://archive.ubuntu.com/ubuntu/
```

Adjust `noble` to your Ubuntu release. The runtime bind-mounts `/dev` and
mounts `/proc` and `/sys` itself, so the rootfs does not need those populated.

`minbase` does not include `ip` or `ping`. If you already created a rootfs,
install them into it:

```bash
sudo mount --bind /dev "$HOME/rootfs/dev"
sudo mount -t proc proc "$HOME/rootfs/proc"
sudo mount -t sysfs sysfs "$HOME/rootfs/sys"
sudo chroot "$HOME/rootfs" apt-get update
sudo chroot "$HOME/rootfs" apt-get install -y iproute2 iputils-ping
sudo umount "$HOME/rootfs/proc" "$HOME/rootfs/sys" "$HOME/rootfs/dev"
```

### 3. Run a container

```bash
sudo m3alem run -- /bin/bash
```

You are now PID 1 inside a container named `m3alem`, with its own network
namespace and cgroup limits.

## Usage

```
m3alem run [--cpu PCT] [--mem MiB] [--pids N] [--rootfs PATH] [--overlay] -- CMD [ARGS...]
m3alem ps
m3alem rm [--force] ID
m3alem help
```

### `run` flags

| Flag | Default | Description |
| --- | --- | --- |
| `--cpu` | `0.1` | CPU quota as a fraction of one CPU (written to `cpu.max`) |
| `--mem` | `128` | Memory limit in MiB (written to `memory.max`) |
| `--pids` | `16` | Maximum number of PIDs (written to `pids.max`) |
| `--rootfs` | detected | Path to the container root filesystem |
| `--overlay` | off | Mount an overlayfs writable layer; the base rootfs stays read-only |

Examples:

```bash
# Interactive shell
sudo m3alem run -- /bin/bash

# Tighter limits
sudo m3alem run --cpu 0.5 --mem 256 --pids 32 -- /bin/bash

# One-off command
sudo m3alem run -- /bin/sh -c 'uname -a && cat /proc/self/cgroup'

# Explicit rootfs
sudo m3alem run --rootfs /srv/rootfs -- /bin/sh

# Network check (NAT through the host)
sudo m3alem run -- /bin/sh -c 'ping -c 2 8.8.8.8'

# Copy-on-write rootfs: writes stay in a per-container overlay layer
sudo m3alem run --overlay -- /bin/bash
```

### `ps`

Lists known containers. Reads state from `/run/m3alem`, so it does **not**
need root:

```console
$ m3alem ps
ID            PID    STATUS    COMMAND
9f3c1a7b2e04  12345  running   /bin/bash
1b77d0c4a9ef  12201  stopped   /bin/sh
```

### `rm`

Removes a container's host resources and state. Use `--force` to kill a
running container first:

```bash
sudo m3alem rm <ID>
sudo m3alem rm --force <ID>
```

`rm` tears down, in order: cgroup (with `cgroup.kill`), netns, host veth and
the container's iptables rules.

## Overlay filesystem

Pass `--overlay` to run on a writable overlay instead of writing into the base
rootfs:

```bash
sudo m3alem run --overlay -- /bin/bash
```

m3alem mounts an overlayfs with:

| Layer | Path |
| --- | --- |
| lowerdir (read-only) | your rootfs |
| upperdir (writes) | `/run/m3alem/<id>/overlay/upper` |
| workdir | `/run/m3alem/<id>/overlay/work` |
| merged (becomes `/`) | `/run/m3alem/<id>/overlay/merged` |

Inside the container the root is an overlay mount:

```console
root@m3alem:/# grep ' / ' /proc/mounts
overlay / overlay rw,relatime,lowerdir=/home/you/rootfs,upperdir=/run/m3alem/<id>/overlay/upper,workdir=/run/m3alem/<id>/overlay/work 0 0
```

Writes go to the upper layer, so the base rootfs is untouched. Because the
layer lives under the container state directory on `/run` (tmpfs), it is
ephemeral and memory-backed; `m3alem rm <id>` deletes it.

Without `--overlay`, m3alem bind-mounts the rootfs directly (the original
behavior), so writes persist in the rootfs.

## Verify it works

```console
$ sudo m3alem run -- /bin/bash

root@m3alem:/# hostname
m3alem

root@m3alem:/# echo $$
1

root@m3alem:/# cat /proc/self/cgroup
0::/user.slice/user-1000.slice/m3alem-<id>

root@m3alem:/# ip -4 addr show
1: lo: <LOOPBACK,UP> ...
    inet 127.0.0.1/8 scope host lo
2: vethc-xxxxxx: <BROADCAST,MULTICAST,UP> ...
    inet 10.200.1.1xx/24 scope global vethc-xxxxxx

root@m3alem:/# ping -c 2 8.8.8.8
2 packets transmitted, 2 received, 0% packet loss

root@m3alem:/# exit
<id>
```

From the host, while it runs:

```bash
m3alem ps
sudo ip netns list
sudo iptables -t nat -S POSTROUTING | grep m3alem
```

## Configuration

m3alem resolves the root filesystem in this order:

1. `--rootfs PATH` (per run)
2. `M3ALEM_ROOTFS` (environment)
3. `<invoking user's home>/rootfs`

When run through `sudo`, the invoking user is recovered from `SUDO_USER`, so
`sudo m3alem run -- /bin/bash` looks in **your** home, not `/root`. The cgroup
parent is derived the same way from `SUDO_UID`, so it works for any UID, not
just `1000`.

```bash
# Explicit flag (recommended)
sudo m3alem run --rootfs /srv/rootfs -- /bin/bash

# Environment variable (sudo strips env by default; assign it on the command)
sudo M3ALEM_ROOTFS=/srv/rootfs m3alem run -- /bin/bash
```

## Repository layout

```
cmd/m3alem/            CLI entry point: run, init, ps, rm, help
internal/container/
  run.go               config, rootfs detection, lifecycle
  host.go              cgroup join, netns, veth, iptables setup
  namespaces.go        re-exec into namespaces, init, pivot_root, exec
  cgroups.go           cgroup v2 limits and cgroup.kill
  state.go             /run/m3alem state, IDs, liveness
  ps.go                list containers
  rm.go                teardown host resources
docs/architecture.md   deep dive into the implementation
scripts/host-prep.sh   legacy manual setup (not used by the CLI)
launcher.sh            legacy hand-written demo (not used by the CLI)
```

## Troubleshooting

### `run requires root: use sudo`

Run `run` and `rm` with `sudo`. `ps` does not need root.

### `rootfs "..." not found`

Point m3alem at a real rootfs:

```bash
sudo m3alem run --rootfs "$HOME/rootfs" -- /bin/bash
```

If you do not have one, create it with `debootstrap` (see
[Quick start](#quick-start)).

### `cgroup.procs missing at ... (controllers not delegated?)`

m3alem writes to `/sys/fs/cgroup/user.slice/user-<uid>.slice`. Check that the
controllers are delegated there:

```bash
cat /sys/fs/cgroup/user.slice/user-$(id -u).slice/cgroup.controllers
# expected: cpuset cpu io memory hugetlb pids rdma misc
```

If this file is missing, enable systemd (on WSL2: `[boot] systemd=true` in
`/etc/wsl.conf`, then `wsl --shutdown`) and start a user session.

### `bind ... no such file or directory`

The rootfs path does not exist from the host mount namespace. Verify it with
`ls -ld <path>` and pass an absolute path via `--rootfs`.

### `container <id> is running (pid ...)`

Stop it first:

```bash
sudo m3alem rm --force <id>
```

### Leftover netns / veth / iptables after a crash

If the state directory is gone but host resources remain, remove them
manually:

```bash
sudo ip netns del m3alem-<id>
sudo ip link del veth-<last6>
sudo iptables -t nat -D POSTROUTING -s 10.200.1.1xx/32 -m comment --comment m3alem:m3alem-<id> -j MASQUERADE
```

### WSL2: everything vanished after `wsl --shutdown`

Expected. WSL2 does not preserve network namespaces, veth devices, iptables
rules or `/run` across a shutdown. Re-run `m3alem run`; it recreates what it
needs.

### DNS does not work inside the container

The runtime does not configure DNS. Add a working `/etc/resolv.conf` to your
rootfs.

### `ip: command not found` / `ping: command not found`

Those tools are not part of a `debootstrap --variant=minbase` rootfs. Install
them into the rootfs (see [Quick start](#quick-start)) or use a fuller rootfs.

### Overlay mount fails (`invalid argument`, `not supported`)

The rootfs must be on a filesystem that supports overlayfs, and the upper and
work directories must be on the same filesystem. m3alem puts them on `/run`
(tmpfs), which works on WSL2 and normal Linux. If your rootfs lives on a
filesystem without overlay support, run without `--overlay`.

## Limitations

- **No image support.** You supply a rootfs; there is no registry/OCI pull.
- **Single-layer overlay.** `--overlay` provides one writable upper layer;
  there is no multi-layer image graph.
- **No user namespaces.** The container's root is the host's root. This is a
  teaching project; run it only in a disposable environment.
- **No seccomp, capabilities dropping, or LSM policy.**
- **No port publishing, `exec`, `logs` or `attach`.**
- **One flat network.** Container IPs are `10.200.1.(100 + hash % 100)`, so
  collisions are possible with many containers.
- **PID 1 is your command.** There is no init/reaper or signal forwarding.
- **Linux only**, and it requires root.

## Roadmap

- [ ] `exec` and `logs`
- [x] Optional overlayfs writable layer
- [ ] OCI image pull + multi-layer images
- [ ] User namespaces and capability dropping
- [ ] seccomp profile
- [ ] Port publishing (`-p`)
- [ ] Container DNS
- [ ] Collision-free IP allocation
- [ ] Integration tests in CI

## References

- [`namespaces(7)`](https://man7.org/linux/man-pages/man7/namespaces.7.html)
- [`cgroup v2` documentation](https://docs.kernel.org/admin-guide/cgroup-v2.html)
- [`pivot_root(2)`](https://man7.org/linux/man-pages/man2/pivot_root.2.html)
- [runc](https://github.com/opencontainers/runc) — the real thing

## License

No license has been specified yet. Add a `LICENSE` file before redistributing
or using this project beyond personal learning.
