#!/bin/sh
# Makes a WireGuard key pair and tunnel address for every node, once.
set -eu
i=1
for n in laptop devbox homelab; do
	if [ ! -f "/wg/$n.key" ]; then
		umask 077
		wg genkey >"/wg/$n.key"
		wg pubkey <"/wg/$n.key" >"/wg/$n.pub"
		echo "10.13.0.$i" >"/wg/$n.addr"
	fi
	i=$((i + 1))
done
