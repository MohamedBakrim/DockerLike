#!/bin/bash
# Runs one process with all our isolation active.
set -euo pipefail

ROOTFS="/home/MedBak/mycontainer/rootfs"
NETNS="mycontainer-ns"
CGROUP="/sys/fs/cgroup/user.slice/user-1000.slice/mycontainer"

# Ensure cgroup exists and apply limits.
if [ ! -d "$CGROUP" ]; then
    mkdir -p "$CGROUP"
fi
echo "10000 100000" > "$CGROUP/cpu.max"
echo "134217728"    > "$CGROUP/memory.max"
echo "16"           > "$CGROUP/pids.max"

# Enter the cgroup FIRST so all children inherit it.
echo $$ > "$CGROUP/cgroup.procs"

# Enter netns + unshare, then mount and pivot.
exec ip netns exec "$NETNS" \
    unshare --pid --uts --mount --ipc --fork --mount-proc \
    bash -c '
        set -euo pipefail
        ROOTFS="'"$ROOTFS"'"

        mount --make-rprivate /
        mount --bind "$ROOTFS" "$ROOTFS"
        mount -t proc  proc  "$ROOTFS/proc"
        mount -t sysfs sysfs "$ROOTFS/sys"
        mount --rbind /dev  "$ROOTFS/dev"

        cd "$ROOTFS"

        # pivot_root needs old_root to be a directory inside the new root.
        mkdir -p old_root

        pivot_root . old_root
        umount -l /old_root
        rmdir /old_root 2>/dev/null || true

        hostname mycontainer
        exec /bin/bash
    '