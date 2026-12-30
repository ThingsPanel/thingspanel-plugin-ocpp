#!/bin/bash
set -Eeuo pipefail
umask 022
[[ "$GITHUB_REPOSITORY" == ThingsPanel/thingspanel-plugin-ocpp && "$GITHUB_EVENT_NAME" == pull_request && "$GITHUB_HEAD_REF" == sam/tp819-ocpp-monitor-freshness && "$GITHUB_REF" == refs/pull/2/merge ]]
[[ "$RUNNER_ENVIRONMENT" == github-hosted && "$RUNNER_OS" == Linux && "$RUNNER_ARCH" == "$EXPECTED_RUNNER_ARCH" ]]
[[ "$APPROVED_WORKFLOW_HEAD" =~ ^[0-9a-f]{40}$ && "$(git rev-parse HEAD)" == "$APPROVED_WORKFLOW_HEAD" && -z "$(git status --porcelain)" ]]
[[ "$APPROVED_SOURCE" == 5df27f36ff1925394ab67f7bd8db2d1144604028 && "$APPROVED_TREE" == 292539f7e7e1f955e66733a6e09dddbbdfb5c8d4 ]]
[[ "$(git show -s --format=%T "$APPROVED_SOURCE")" == "$APPROVED_TREE" ]]
# Source must be in this exact reviewed workflow history, no arbitrary repo/source checkout.
git merge-base --is-ancestor "$APPROVED_SOURCE" HEAD
[[ "$GITHUB_RUN_ID" =~ ^[0-9]+$ && "$GITHUB_RUN_ATTEMPT" =~ ^[0-9]+$ ]]
case "$EXPECTED_ARCH" in
  amd64) [[ $(uname -m) == x86_64 ]] ;;
  arm64) [[ $(uname -m) == aarch64 ]] ;;
  *) exit 2 ;;
esac
src="$RUNNER_TEMP/ocpp-package-source" out="$RUNNER_TEMP/ocpp-package-output"
test ! -e "$src"; test ! -e "$out"
mkdir -m 700 "$src" "$out"
git archive "$APPROVED_SOURCE" | tar -x -C "$src"
# Verify exact main production Dockerfile shape, two independently retrieved immutable OCI indexes, standard signed UID.
python3 ci/ocpp-package/verify.py source "$src" "$EXPECTED_ARCH"
( cd "$src"; sha256sum -c packaging/license-source.sha256 )
# Do not run arbitrary privileged emulation, change Docker storage or push any registry tag.
# Native builder stage and runtime share exact content-addressed base/source; retain only runtime image in output.
tag="ocpp:review-$EXPECTED_ARCH-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
builder="ocpp:builder-$EXPECTED_ARCH-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
build_ref='golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe'
runtime_ref='gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab'
# Pull by immutable index, check exact native config ID and architecture; base child raw references in verifier.
docker pull --platform "linux/$EXPECTED_ARCH" "$build_ref"
docker pull --platform "linux/$EXPECTED_ARCH" "$runtime_ref"
docker image inspect "$build_ref" > "$RUNNER_TEMP/build-base.json"
docker image inspect "$runtime_ref" > "$RUNNER_TEMP/runtime-base.json"
python3 ci/ocpp-package/verify.py bases "$RUNNER_TEMP" "$EXPECTED_ARCH"
docker build --platform "linux/$EXPECTED_ARCH" --pull --target build -t "$builder" "$src"
docker build --platform "linux/$EXPECTED_ARCH" --pull -t "$tag" "$src"
# Stopped containers only; runtime has no shell. Compare actual packaged app + notices with same builder-stage bytes.
b=$(docker create --entrypoint /app "$builder")
c=$(docker create "$tag")
trap 'docker rm "$b" "$c" >/dev/null 2>&1 || true' EXIT
mkdir -p "$RUNNER_TEMP/builder-copy" "$RUNNER_TEMP/runtime-copy"
docker cp "$b:/app" "$RUNNER_TEMP/builder-copy/app"
docker cp "$c:/app" "$RUNNER_TEMP/runtime-copy/app"
docker cp "$b:/runtime-licenses" "$RUNNER_TEMP/builder-copy/licenses"
# Enumerate the actual toolchain originals in the same immutable builder,
# rootless, no network; copy only notice files from stopped builder container.
mkdir -m 755 "$RUNNER_TEMP/builder-copy/toolchain"
docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges --user 65534:65534 --entrypoint /bin/sh "$builder" -c 'set -eu; cd /usr/local/go; printf "%s\n" LICENSE PATENTS; cd src; if [ -d vendor ]; then find vendor -type f \( -name LICENSE -o -name LICENSE.txt -o -name NOTICE -o -name NOTICE.md -o -name NOTICE.txt -o -name PATENTS -o -name COPYING \) | LC_ALL=C sort; fi; if [ -f crypto/internal/boring/LICENSE ]; then printf "%s\n" crypto/internal/boring/LICENSE; fi' > "$RUNNER_TEMP/toolchain-files.txt"
while IFS= read -r n; do
  case "$n" in
    LICENSE|PATENTS) orig="/usr/local/go/$n" ;;
    vendor/*|crypto/internal/boring/LICENSE) [[ "$n" != *..* && "$n" =~ ^[A-Za-z0-9_./-]+$ ]]; orig="/usr/local/go/src/$n" ;;
    *) exit 2 ;;
  esac
  dst="$RUNNER_TEMP/builder-copy/toolchain/$n"
  mkdir -p "$(dirname "$dst")"
  test ! -e "$dst"
  docker cp "$b:$orig" "$dst"
  chmod 0644 "$dst"
done < "$RUNNER_TEMP/toolchain-files.txt"
docker cp "$c:/licenses" "$RUNNER_TEMP/runtime-copy/licenses"
docker image inspect "$tag" > "$RUNNER_TEMP/runtime-inspect.json"
# Docker 28+ save format has combined OCI and Docker manifests. If not exact supported archive, fail (no fallback).
tarfile="$RUNNER_TEMP/ocpp-image-linux-$EXPECTED_ARCH.raw.tar"
docker image save --output "$tarfile" "$tag"
python3 ci/ocpp-package/verify.py archive "$src" "$RUNNER_TEMP" "$out" "$EXPECTED_ARCH" "$tag"
