#!/bin/sh
# Makes each node's home in the shared volume: a mesh CA on the first node,
# certs for the others from `herd mesh invite` and `herd mesh join`, and a
# config.yaml with the mesh switched on. Runs once; a second run keeps what
# is there.
#
# HERD_MESH_TRANSPORT is mtls (default) or plain. HERD_MESH_ADDRS lists
# name=host:port for every node, as the other nodes should dial it.
set -eu

transport=${HERD_MESH_TRANSPORT:-mtls}
addrs=${HERD_MESH_ADDRS:-laptop=laptop:7071 devbox=devbox:7071 homelab=homelab:7071}
first=${addrs%%=*}

home() { echo "/homes/$1/.herd"; }

for pair in $addrs; do
	name=${pair%%=*}
	mkdir -p "$(home "$name")" "/homes/$name/code"
done

if [ "$transport" = mtls ] && [ ! -f "$(home "$first")/mesh/ca.key" ]; then
	HERD_HOME=$(home "$first") herd mesh init "$first" >/dev/null
	for pair in $addrs; do
		name=${pair%%=*}
		[ "$name" = "$first" ] && continue
		HERD_HOME=$(home "$first") herd mesh invite "$name" "/tmp/invite-$name" >/dev/null
		HERD_HOME=$(home "$name") herd mesh join "/tmp/invite-$name" >/dev/null
		rm -r "/tmp/invite-$name"
	done
fi

for pair in $addrs; do
	name=${pair%%=*}
	cfg=$(home "$name")/config.yaml
	[ -f "$cfg" ] && continue
	{
		echo "modules:"
		echo "  divergence: true"
		echo "  duplicate_repos: true"
		echo "git:"
		echo "  repos: [/home/herd/code/gantry-ops]"
		echo "mesh:"
		echo "  enabled: true"
		echo "  name: $name"
		echo "  listen: \":7071\""
		echo "  transport: $transport"
		echo "  interval: 2s"
		echo "  peers:"
		for other in $addrs; do
			[ "${other%%=*}" = "$name" ] && continue
			echo "    - {name: ${other%%=*}, addr: ${other#*=}}"
		done
	} >"$cfg"
done

chown -R 10001:10001 /homes
