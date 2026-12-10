#!/usr/bin/env bash
# Installs a release archive from dist/ the way `terraform init` installs a
# registry provider (a packed filesystem mirror, with checksums recorded in
# .terraform.lock.hcl), then applies and destroys the static Foo Link
# example against two local Foo gateways.
#
# Usage: scripts/release-smoke.sh [dist-dir]   (after goreleaser release --snapshot)
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dist="${1:-$root/dist}"
os="$(go env GOOS)"
arch="$(go env GOARCH)"
zip="$(ls "$dist"/terraform-provider-terralink_*_"${os}_${arch}".zip | head -1)"
version="$(basename "$zip" | sed -E "s/^terraform-provider-terralink_(.*)_${os}_${arch}\.zip$/\1/")"
sums="$dist/terraform-provider-terralink_${version}_SHA256SUMS"

work="$(mktemp -d)"
gw_pids=()
cleanup() {
  for pid in "${gw_pids[@]}"; do kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT

echo "archive: $(basename "$zip") (version $version)"
(cd "$dist" && grep " $(basename "$zip")\$" "$(basename "$sums")" | shasum -a 256 -c -)

mirror="$work/mirror/registry.terraform.io/aurimasniekis/terralink"
mkdir -p "$mirror"
cp "$zip" "$mirror/"
cat > "$work/terraformrc" <<RC
provider_installation {
  filesystem_mirror {
    path    = "$work/mirror"
    include = ["registry.terraform.io/aurimasniekis/terralink"]
  }
  direct {
    exclude = ["registry.terraform.io/aurimasniekis/terralink"]
  }
}
RC

# The example, pinned to the snapshot version.
cp -R "$root/examples/foo-link/terraform/static" "$work/project"
sed -i.bak "s#\.\./\.\./schemas/foo\.schema\.json#$root/examples/foo-link/schemas/foo.schema.json#" "$work/project/terralink.hcl"
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
p1="$(free_port)"
p2="$(free_port)"
python3 - "$work/project/main.tf" "$version" "$p1" "$p2" <<'PY'
import sys
path, version, p1, p2 = sys.argv[1:]
s = open(path).read()
s = s.replace('source = "aurimasniekis/terralink"', 'source  = "aurimasniekis/terralink"\n      version = "= %s"' % version)
s = s.replace("127.0.0.1:8080", "127.0.0.1:" + p1).replace("127.0.0.1:8081", "127.0.0.1:" + p2)
open(path, "w").write(s)
PY

token="smoke-$RANDOM$RANDOM"
go build -o "$work/foo-gateway" "$root/examples/foo-link/cmd/foo-gateway"
for port in "$p1" "$p2"; do
  FOO_API_TOKEN="$token" "$work/foo-gateway" -addr "127.0.0.1:$port" >"$work/gw-$port.log" 2>&1 &
  gw_pids+=($!)
done
for port in "$p1" "$p2"; do
  for _ in $(seq 50); do curl -fsS "http://127.0.0.1:$port/.well-known/terralink" >/dev/null 2>&1 && break; sleep 0.1; done
done
for pid in "${gw_pids[@]}"; do
  kill -0 "$pid" 2>/dev/null || { echo "a gateway failed to start:"; cat "$work"/gw-*.log; exit 1; }
done

# A clean environment: no developer TF_* variables or credentials.
tf() {
  env -i PATH="$PATH" HOME="$work" TF_CLI_CONFIG_FILE="$work/terraformrc" TF_IN_AUTOMATION=1 CHECKPOINT_DISABLE=1 \
    TF_VAR_foo_api_token="$token" terraform -chdir="$work/project" "$@"
}
tf init -input=false >"$work/init.log" 2>&1 || { cat "$work/init.log"; exit 1; }
grep -q "h1:" "$work/project/.terraform.lock.hcl"
tf apply -auto-approve -input=false -no-color >"$work/apply.log" 2>&1 || { cat "$work/apply.log"; cat "$work"/gw-*.log; exit 1; }
tf plan -detailed-exitcode -input=false >/dev/null  # exit 0: no drift after apply
tf destroy -auto-approve -input=false >/dev/null
echo "release smoke test passed: $(terraform version | head -1), $os/$arch, $version"
