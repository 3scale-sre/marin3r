#!/usr/bin/env bash
# Coordinate temporary host changes across opted-in runs in every worktree.
set -euo pipefail

if [[ $# != 2 || ( "$1" != raise && "$1" != restore ) ]]; then
	echo "usage: inotify.sh raise|restore STATE_FILE" >&2
	exit 2
fi
action="$1"
state="$(realpath -m "$2")"
shared="${XDG_RUNTIME_DIR:-/tmp}/marin3r-e2e-inotify-$UID"
mkdir -p "$shared/active"
exec {lock}>"$shared/lock"
flock "$lock"
key="$(printf '%s' "$state" | sha256sum)"
key="${key%% *}"
participant="$shared/active/$key"
current="$(sysctl -n fs.inotify.max_user_instances)"

set_limit() {
	if (( EUID == 0 )); then
		sysctl -w "fs.inotify.max_user_instances=$1"
		return
	fi
	if ! sudo -n sysctl -w "fs.inotify.max_user_instances=$1"; then
		echo "cannot change fs.inotify.max_user_instances; configure noninteractive sudo or set the required limit manually" >&2
		return 1
	fi
}

if [[ "$action" == raise ]]; then
	# If another run raised the limit, join it even though it is high enough.
	# The last participant, not necessarily the first, restores the old value.
	if (( current >= 512 )) && [[ ! -f "$shared/original" ]]; then
		exit 0
	fi
	if [[ -e "$state" && ( ! -f "$participant" || "$(cat "$state")" != "$key" ) ]]; then
		echo "refusing to overwrite unrelated inotify state at $state" >&2
		exit 1
	fi
	if [[ ! -f "$shared/original" ]]; then
		printf '%s\n' "$current" >"$shared/original"
	fi
	mkdir -p "$(dirname "$state")"
	printf '%s\n' "$key" >"$state"
	printf '%s\n' "$state" >"$participant"
	if (( current < 512 )); then
		set_limit 512
	fi
	exit 0
fi

if [[ ! -e "$state" ]]; then
	exit 0
fi
if [[ ! -f "$participant" || "$(cat "$state")" != "$key" || "$(cat "$participant")" != "$state" ]]; then
	echo "refusing to restore inotify from unrecognized state at $state" >&2
	exit 1
fi

shopt -s nullglob
participants=("$shared/active/"*)
if (( ${#participants[@]} == 1 )); then
	original="$(cat "$shared/original")"
	if [[ ! "$original" =~ ^[0-9]+$ ]]; then
		echo "invalid saved inotify limit in $shared/original" >&2
		exit 1
	fi
	if (( current != 512 && current != original )); then
		echo "inotify limit changed externally to $current; refusing to overwrite it with $original (state retained at $state)" >&2
		exit 1
	fi
	if (( current != original )); then
		set_limit "$original"
	fi
	rm "$shared/original"
fi
rm "$participant" "$state"
