#!/usr/bin/env bash
# Builds the documentation site: main at the root, plus an archived build of
# every released tag listed in docs/versions.json under v/<tag>/.
# Output: docs/.vitepress/dist
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
base="${DOCS_SITE_BASE:-/terraform-provider-terralink/}"
cd "$root/docs"
pnpm install --frozen-lockfile >/dev/null
pnpm build
dist="$root/docs/.vitepress/dist"

tmp="$(mktemp -d)"
trap 'git -C "$root" worktree prune; rm -rf "$tmp"' EXIT
for tag in $(node -e 'for (const v of require(process.argv[1])) console.log(v)' "$root/docs/versions.json"); do
  case "$tag" in v[0-9]*) ;; *) echo "bad tag in versions.json: $tag" >&2; exit 1 ;; esac
  echo "building docs for $tag"
  wt="$tmp/$tag"
  git -C "$root" worktree add --detach "$wt" "$tag" >/dev/null
  # The tag's own docs, with the current version list so every build links
  # to every release.
  cp "$root/docs/versions.json" "$wt/docs/versions.json"
  (cd "$wt/docs" && pnpm install --frozen-lockfile >/dev/null &&
    DOCS_BASE="${base}v/$tag/" DOCS_VERSION="$tag" pnpm build >/dev/null)
  mkdir -p "$dist/v"
  cp -R "$wt/docs/.vitepress/dist" "$dist/v/$tag"
  git -C "$root" worktree remove --force "$wt"
done
echo "site built in $dist"
