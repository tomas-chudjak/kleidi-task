#!/usr/bin/env bash
# Publish a release from this machine:  task release VERSION=0.2.0
# Build everything without publishing:  task release VERSION=0.2.0 DRY_RUN=1
#
# Move the changes from "Unreleased" to "## [VERSION] - DATE" in CHANGELOG.md,
# then commit and push main first. That section becomes the release notes.
set -euo pipefail
cd "$(dirname "$0")/.."

TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"
version="${1:-}"
dry_run="${2:-}"
tag="v$version"

build() {
  rm -rf dist && mkdir dist
  local target os arch bin name
  for target in $TARGETS; do
    os="${target%/*}" arch="${target#*/}" bin=klt
    [[ "$os" == windows ]] && bin=klt.exe
    name="kleidi-task_${version}_${os}_${arch}"
    echo "building $name"
    mkdir "dist/$name"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
      -ldflags "-s -w -X github.com/tomas-chudjak/kleidi-task/internal/cli.version=$version" \
      -o "dist/$name/$bin" ./cmd/klt || return 1
    cp README.md CHANGELOG.md "dist/$name/" || return 1
    if [[ "$os" == windows ]]; then
      (cd "dist/$name" && zip -q "../$name.zip" ./*) || return 1
    else
      tar -czf "dist/$name.tar.gz" -C "dist/$name" . || return 1
    fi
    rm -r "dist/$name"
  done
  (cd dist && sha256sum -- * > ../checksums.tmp && mv ../checksums.tmp checksums.txt)
}

fail() { echo "release: $*" >&2; exit 1; }

[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "give a version such as 0.2.0"

notes="$(mktemp)"
trap 'rm -f "$notes"' EXIT
awk -v head="## [$version]" '
  index($0, head) == 1 { found = 1; next }
  found && /^## \[/    { exit }
  found                { print }
' CHANGELOG.md > "$notes"
command -v zip >/dev/null || fail "install zip first"
grep -q '[^[:space:]]' "$notes" || fail "CHANGELOG.md has no section '## [$version]'"

if [[ -z "$dry_run" ]]; then
  gh auth status >/dev/null 2>&1 || fail "run 'gh auth login' first"
  [[ "$(git branch --show-current)" == main ]] || fail "switch to main"
  [[ -z "$(git status --porcelain)" ]] || fail "commit or stash your changes"
  git fetch --quiet --tags origin
  [[ "$(git rev-parse HEAD)" == "$(git rev-parse origin/main)" ]] || fail "main differs from origin/main"
  ! git rev-parse --quiet --verify "refs/tags/$tag" >/dev/null || fail "$tag already exists"
fi

go vet ./...
go test -count=1 ./...

if [[ -n "$dry_run" ]]; then
  build || fail "build failed"
  echo "Dry run: packages are in dist/, nothing was published."
  exit 0
fi

build || fail "build failed, nothing was published"

git tag -a "$tag" -m "$tag"
git push origin "refs/tags/$tag"
gh release create "$tag" --verify-tag --title "$tag" --notes-file "$notes" \
  dist/*.tar.gz dist/*.zip dist/checksums.txt ||
  fail "$tag is pushed but the GitHub release failed; packages are in dist/, upload them with 'gh release create $tag'"
