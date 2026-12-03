#!/usr/bin/env bash
# Idempotent host-side setup for m3alem. Safe to re-run. WSL note: netns,
# veth, and iptables rules do not survive `wsl --shutdown`, so run this at
# the start of every WSL session.
set -euo pipefail

NETNS=m3alem-ns
VETH_HOST=veth-host
VETH_CONT=veth-cont
SUBNET=10.200.1.0/24
HOST_IP=10.200.1.1
CONT_IP=10.200.1.2

if [[ $EUID -ne 0 ]]; then
  echo "must be root: sudo $0" >&2
  exit 1
fi

HOST_IFACE=$(ip route get 8.8.8.8 | awk '/dev/ {for (i=1;i<=NF;i++) if ($i=="dev") print $(i+1)}')
if [[ -z "${HOST_IFACE}" ]]; then
  echo "could not determine HOST_IFACE" >&2
  exit 1
fi
echo "HOST_IFACE=${HOST_IFACE}"

# netns
ip netns list | grep -qx "${NETNS}" || ip netns add "${NETNS}"

# veth pair
if ! ip link show "${VETH_HOST}" >/dev/null 2>&1; then
  ip link add "${VETH_HOST}" type veth peer name "${VETH_CONT}"
  ip link set "${VETH_CONT}" netns "${NETNS}"
fi

ip addr replace "${HOST_IP}/24" dev "${VETH_HOST}"
ip link set "${VETH_HOST}" up

ip netns exec "${NETNS}" ip addr replace "${CONT_IP}/24" dev "${VETH_CONT}"
ip netns exec "${NETNS}" ip link set "${VETH_CONT}" up
ip netns exec "${NETNS}" ip link set lo up
ip netns exec "${NETNS}" ip route replace default via "${HOST_IP}"

# NAT + forwarding
sysctl -qw net.ipv4.ip_forward=1
iptables -t nat -C POSTROUTING -s "${SUBNET}" -o "${HOST_IFACE}" -j MASQUERADE 2>/dev/null || \
  iptables -t nat -A POSTROUTING -s "${SUBNET}" -o "${HOST_IFACE}" -j MASQUERADE
iptables -C FORWARD -i "${VETH_HOST}" -o "${HOST_IFACE}" -j ACCEPT 2>/dev/null || \
  iptables -A FORWARD -i "${VETH_HOST}" -o "${HOST_IFACE}" -j ACCEPT
iptables -C FORWARD -i "${HOST_IFACE}" -o "${VETH_HOST}" -m state --state RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || \
  iptables -A FORWARD -i "${HOST_IFACE}" -o "${VETH_HOST}" -m state --state RELATED,ESTABLISHED -j ACCEPT

# cgroup leaf (controllers are already delegated on this host)
mkdir -p /sys/fs/cgroup/user.slice/user-1000.slice/m3alem
echo "controllers: $(cat /sys/fs/cgroup/user.slice/user-1000.slice/m3alem/cgroup.controllers)"

echo "host prep complete"