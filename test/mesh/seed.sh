#!/bin/sh
# Clones the shared remote into every node's home, so each machine has a
# copy of the same repo for the drift tests.
set -eu
for dir in /homes/*/code; do
	[ -d "$dir/gantry-ops/.git" ] || git clone -q git://git-remote/gantry-ops.git "$dir/gantry-ops"
done
