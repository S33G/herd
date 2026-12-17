#!/bin/sh
# Clones the shared remote into every node's home, so each machine has a
# copy of the same repo for the drift tests.
set -eu
for dir in /homes/*/code; do
	[ -d "$dir/herd/.git" ] || git clone -q git://git-remote/herd.git "$dir/herd"
done
