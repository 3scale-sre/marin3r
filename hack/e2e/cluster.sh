#!/usr/bin/env bash
# Only cluster, registry and shared platform lifecycle belongs in shell. Go owns
# candidate images, MARIN3R installation, namespaces, tests and diagnostics.
set -euo pipefail

action=""
kind_bin=""
kubeconfig=""
artifacts=""
owner=""
cluster_name=""
node_image=""
config_file="test/kind-e2e.yaml"
registry_name=""
registry_image="docker.io/library/registry:2.8.3@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373"
container_tool="podman"
install_olm="false"
operator_sdk=""
olm_version="v0.46.0"

usage() {
	cat <<'EOF'
Usage: cluster.sh create|delete --kind PATH --name NAME --registry-name NAME \
  --artifacts DIR --owner TOKEN [--container-tool docker|podman] \
  [--kubeconfig PATH] [--node-image IMAGE] [--config FILE] [--olm] [--operator-sdk PATH]
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	create|delete) action="$1"; shift ;;
	--kind) kind_bin="$2"; shift 2 ;;
	--kubeconfig) kubeconfig="$2"; shift 2 ;;
	--artifacts) artifacts="$2"; shift 2 ;;
	--owner) owner="$2"; shift 2 ;;
	--name) cluster_name="$2"; shift 2 ;;
	--node-image) node_image="$2"; shift 2 ;;
	--config) config_file="$2"; shift 2 ;;
	--registry-name) registry_name="$2"; shift 2 ;;
	--container-tool) container_tool="$2"; shift 2 ;;
	--olm) install_olm="true"; shift ;;
	--operator-sdk) operator_sdk="$2"; shift 2 ;;
	-h|--help) usage; exit 0 ;;
	*) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
	esac
done

if [[ -z "$action" || -z "$kind_bin" || -z "$cluster_name" || -z "$registry_name" ||
	-z "$artifacts" || ! "$owner" =~ ^[a-f0-9]{32}$ ]]; then
	usage >&2
	exit 2
fi
if [[ ! "$cluster_name" =~ ^[a-z0-9][a-z0-9-]*[a-z0-9]$ || ${#cluster_name} -gt 63 ||
	! "$registry_name" =~ ^[a-z0-9][a-z0-9-]*[a-z0-9]$ || ${#registry_name} -gt 63 ]]; then
	echo "cluster and registry names must be lowercase DNS labels of 2-63 characters" >&2
	exit 2
fi
case "$container_tool" in
podman|docker) export KIND_EXPERIMENTAL_PROVIDER="$container_tool" ;;
*) echo "unsupported container runtime: $container_tool" >&2; exit 2 ;;
esac

ownership_dir="$artifacts/.infrastructure-owner"
if [[ "$action" == "delete" ]]; then
	# A refused or interrupted create must never tear down another invocation.
	if [[ ! -f "$ownership_dir/owner" || "$(<"$ownership_dir/owner")" != "$owner" ]]; then
		exit 0
	fi
fi

# Serialize the existing-name check, cluster create and teardown even when two
# invocations request the same cluster name with different artifact directories.
lock_dir="${XDG_RUNTIME_DIR:-/tmp}/marin3r-e2e-locks-$UID"
mkdir -p "$lock_dir"
exec {cluster_lock}>"$lock_dir/$cluster_name.lock"
flock "$cluster_lock"

# Only the controlling shell owns the lock. Detached runtime helpers must not
# retain it after this invocation returns and block the subsequent teardown.
(
exec {cluster_lock}>&-

if [[ "$action" == "delete" ]]; then
	status=0
	if [[ -f "$ownership_dir/cluster-name" ]]; then
		if [[ "$(<"$ownership_dir/cluster-name")" == "$cluster_name" ]]; then
			if "$kind_bin" delete cluster --name "$cluster_name"; then
				rm -f "$ownership_dir/cluster-name"
			else
				status=$?
			fi
		else
			echo "refusing to delete cluster: ownership marker does not match $cluster_name" >&2
			status=1
		fi
	fi
	if [[ -s "$artifacts/registry-container-id" ]]; then
		registry_id="$(<"$artifacts/registry-container-id")"
		actual_id="$("$container_tool" inspect --format '{{.Id}}' "$registry_name")" || actual_id=""
		if [[ -n "$actual_id" && "$actual_id" == "$registry_id" ]]; then
			if "$container_tool" rm -f "$registry_id"; then
				rm -f "$artifacts/registry-container-id"
			else
				status=$?
			fi
		else
			echo "refusing to delete registry: container $registry_name does not match recorded ID $registry_id" >&2
			status=1
		fi
	fi
	exit "$status"
fi

if [[ -z "$kubeconfig" || -z "$artifacts" || -z "$node_image" ]]; then
	echo "--kubeconfig, --artifacts and --node-image are required for create" >&2
	exit 2
fi
if [[ "$install_olm" == "true" && -z "$operator_sdk" ]]; then
	echo "--operator-sdk is required with --olm" >&2
	exit 2
fi

# Fail before creating infrastructure. Never alter the host's sysctls.
for tool in "$container_tool" "$kind_bin" kubectl git go make curl df flock; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "required host tool '$tool' is not installed" >&2
		exit 1
	fi
done
if [[ "${E2E_MODE:-}" == "olm-upgrade" ]] && ! command -v skopeo >/dev/null 2>&1; then
	echo "skopeo is required to resolve the immutable upgrade baseline" >&2
	exit 1
fi
if ! "$container_tool" info >/dev/null 2>&1; then
	echo "container runtime '$container_tool' is not usable by this user" >&2
	exit 1
fi
if [[ ! -r /proc/sys/fs/inotify/max_user_instances ]]; then
	echo "cannot verify fs.inotify.max_user_instances; Linux host prerequisites are required" >&2
	exit 1
fi
inotify_instances="$(cat /proc/sys/fs/inotify/max_user_instances)"
if (( inotify_instances < 512 )); then
	echo "fs.inotify.max_user_instances=$inotify_instances; at least 512 is required. Rerun the Make target with RAISE_INOTIFY=yes to raise it temporarily and restore it during teardown, or configure the host limit manually." >&2
	exit 1
fi
case "$container_tool" in
podman) storage_root="$("$container_tool" info --format '{{.Store.GraphRoot}}')" ;;
docker) storage_root="$("$container_tool" info --format '{{.DockerRootDir}}')" ;;
esac
available_kb="$(df --output=avail -k "$storage_root")"
available_kb="${available_kb##*$'\n'}"
if [[ ! "$available_kb" =~ ^[[:space:]]*[0-9]+[[:space:]]*$ ]] || (( available_kb < 15 * 1024 * 1024 )); then
	echo "at least 15 GiB of free container storage is required in $storage_root (available KiB:$available_kb)" >&2
	exit 1
fi

mkdir -p "$artifacts" "$(dirname "$kubeconfig")"
if [[ -e "$artifacts/infrastructure.json" || -e "$artifacts/registry-container-id" ]]; then
	echo "refusing to reuse infrastructure artifacts in $artifacts" >&2
	exit 1
fi
# Atomic acquisition also rejects stale ownership and concurrent artifact reuse.
if ! mkdir "$ownership_dir"; then
	echo "refusing to reuse infrastructure ownership in $artifacts" >&2
	exit 1
fi
printf '%s\n' "$owner" >"$ownership_dir/owner"
existing_clusters="$("$kind_bin" get clusters)"
while IFS= read -r existing_cluster; do
	if [[ "$existing_cluster" == "$cluster_name" ]]; then
		echo "refusing to replace existing kind cluster $cluster_name" >&2
		exit 1
	fi
done <<<"$existing_clusters"

cat "$config_file" >"$artifacts/kind.yaml"
# Claim only after the locked existing-name precheck, but before creation, so a
# failed kind bootstrap can still have its partially created nodes removed.
printf '%s\n' "$cluster_name" >"$ownership_dir/cluster-name"
"$kind_bin" create cluster --name "$cluster_name" --kubeconfig "$kubeconfig" \
	--config "$artifacts/kind.yaml" --image "$node_image" --wait 5m
# Record the verified container identity before start, so failed starts are
# cleaned up without ever removing an existing same-name container.
registry_id="$("$container_tool" create --name "$registry_name" --restart=always \
	--network kind -p '127.0.0.1::5000' "$registry_image")"
if [[ ! "$registry_id" =~ ^[a-f0-9]{64}$ ]]; then
	echo "invalid newly created registry container identity '$registry_id'" >&2
	exit 1
fi
printf '%s\n' "$registry_id" >"$artifacts/registry-container-id"
actual_id="$("$container_tool" inspect --format '{{.Id}}' "$registry_id")"
if [[ "$actual_id" != "$registry_id" ]]; then
	echo "cannot verify newly created registry container identity '$registry_id'" >&2
	exit 1
fi
"$container_tool" start "$registry_id"
registry_binding="$("$container_tool" port "$registry_name" 5000/tcp)"
registry_port="${registry_binding##*:}"
if [[ ! "$registry_port" =~ ^[0-9]+$ ]]; then
	echo "cannot determine registry host port from '$registry_binding'" >&2
	exit 1
fi
printf '{"registry":"127.0.0.1:%s","registryName":"%s"}\n' \
	"$registry_port" "$registry_name" >"$artifacts/infrastructure.json"

# Keep all generated configuration local to this run. Both containerd plugin
# paths use hosts.toml, which supports the registry mirror on containerd 1.x/2.x.
cat >"$artifacts/registry-hosts.toml" <<EOF
[host."http://${registry_name}:5000"]
  capabilities = ["pull", "resolve"]
EOF
nodes="$("$kind_bin" get nodes --name "$cluster_name")"
while IFS= read -r node; do
	"$container_tool" exec "$node" mkdir -p "/etc/containerd/certs.d/127.0.0.1:$registry_port"
	"$container_tool" cp "$artifacts/registry-hosts.toml" "$node:/etc/containerd/certs.d/127.0.0.1:$registry_port/hosts.toml"
done <<<"$nodes"

if [[ "$install_olm" == "true" ]]; then
	KUBECONFIG="$kubeconfig" "$operator_sdk" olm install --version "$olm_version" --timeout 5m
else
	kubectl --kubeconfig "$kubeconfig" apply -f \
		https://github.com/jetstack/cert-manager/releases/download/v1.17.2/cert-manager.yaml
	kubectl --kubeconfig "$kubeconfig" -n cert-manager wait \
		--timeout=300s --for=condition=Available deployments --all
fi
)
