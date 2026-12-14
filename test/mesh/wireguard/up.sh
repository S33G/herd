#!/bin/sh
# Brings up wg0 for one node and adds every other node as a peer, reached
# at its sidecar's name on the Docker network. Herd then talks plain TCP
# to the peers' tunnel addresses.
set -eu
me=$WG_NAME
ip link add wg0 type wireguard
wg set wg0 listen-port 51820 private-key "/wg/$me.key"
ip addr add "$(cat "/wg/$me.addr")/24" dev wg0
ip link set wg0 up
for pub in /wg/*.pub; do
	n=$(basename "$pub" .pub)
	[ "$n" = "$me" ] && continue
	# The other sidecars may not be up yet; their names resolve once they are.
	until wg set wg0 peer "$(cat "$pub")" allowed-ips "$(cat "/wg/$n.addr")/32" \
		endpoint "$n-wg:51820" persistent-keepalive 2 2>/dev/null; do
		sleep 0.5
	done
done
touch /tmp/ready
exec sleep infinity
