#!/usr/bin/env bash
# Checks the image scanning pins in config/constants.php (`image_scan.images`) before a release:
#   - the vendor `tag` gives the pinned `digest` on Docker Hub, and on ghcr.io for images with `'ghcr' => true`
#   - images with a known signer have a cosign keyless signature from the vendor's GitHub workflow at that digest
# Needs curl and python3, and cosign or Docker for the signature check. Exits 1 when a check fails.
set -euo pipefail

CONFIG=config/constants.php
COSIGN_IMAGE=ghcr.io/sigstore/cosign/cosign:v2.4.1
# Repository => GitHub repository whose workflows sign the image. Images not listed here publish no signature.
declare -A SIGNERS=(
	[regclient/regctl]=regclient/regclient
)
TOKEN_PARSER='import json, sys
try:
    print(json.load(sys.stdin)["token"])
except Exception:
    sys.exit(1)'
ACCEPT='application/vnd.oci.image.index.v1+json,application/vnd.docker.distribution.manifest.list.v2+json,application/vnd.oci.image.manifest.v1+json,application/vnd.docker.distribution.manifest.v2+json'

BLUE=$'\033[34m' GREEN=$'\033[32m' YELLOW=$'\033[33m' RED=$'\033[31m' RESET=$'\033[0m'
info() { printf '  %sℹ%s %s\n' "$BLUE" "$RESET" "$*"; }
ok() { printf '  %s✔%s %s\n' "$GREEN" "$RESET" "$*"; }
warn() { printf '  %s⚠%s %s\n' "$YELLOW" "$RESET" "$*"; }
fail() {
	printf '  %s✖%s %s\n' "$RED" "$RESET" "$*"
	FAILED=1
}

cd "$(dirname "$0")/.."
FAILED=0

# Prints "tool repo tag digest ghcr" for each pinned image.
pins() {
	python3 -I - "$CONFIG" <<'EOF'
import re, sys
text = open(sys.argv[1]).read()
block = re.search(r"'image_scan' => \[\s*'images' => \[(.*?)\n        \],", text, re.S)
if not block:
    sys.exit("image_scan.images not found in " + sys.argv[1])
for tool, body in re.findall(r"'(\w+)' => \[([^\]]*)\]", block.group(1)):
    fields = dict(re.findall(r"'(\w+)' => ('[^']*'|true|false)", body))
    get = lambda key: fields.get(key, "''").strip("'")
    print(tool, get("repo"), get("tag") or "-", get("digest"), fields.get("ghcr", "false"))
EOF
}

# Prints the digest that a tag gives on a registry, or nothing.
tag_digest() {
	local registry=$1 repo=$2 tag=$3 token host
	case $registry in
	docker.io)
		[[ $repo == */* ]] || repo=library/$repo
		token=$(curl -fsS "https://auth.docker.io/token?service=registry.docker.io&scope=repository:$repo:pull" 2>/dev/null | python3 -Ic "$TOKEN_PARSER") || return 0
		host='registry-1.docker.io'
		;;
	ghcr.io)
		token=$(curl -fsS "https://ghcr.io/token?scope=repository:$repo:pull" 2>/dev/null | python3 -Ic "$TOKEN_PARSER") || return 0
		host='ghcr.io'
		;;
	esac
	curl -fsSI -H "Authorization: Bearer $token" -H "Accept: $ACCEPT" "https://$host/v2/$repo/manifests/$tag" 2>/dev/null |
		tr -d '\r' | awk 'tolower($1) == "docker-content-digest:" { print $2 }'
}

cosign_verify() {
	if command -v cosign >/dev/null 2>&1; then
		cosign verify "$@"
	else
		docker run --rm "$COSIGN_IMAGE" verify "$@"
	fi
}

main() {
	local tool repo tag digest ghcr registry found ref signer pinned
	if ! pinned=$(pins) || [ -z "$pinned" ]; then
		printf '  %s✖%s No scanner image pins found in %s\n' "$RED" "$RESET" "$CONFIG"
		exit 1
	fi
	while read -r tool repo tag digest ghcr; do
		info "$tool: $repo:$tag @ $digest"
		if [ "$tag" = - ]; then
			fail "$tool has no 'tag' in $CONFIG, so the digest cannot be checked against the vendor tag"
			continue
		fi

		local registries=(docker.io)
		[ "$ghcr" = true ] && registries+=(ghcr.io)
		for registry in "${registries[@]}"; do
			found=$(tag_digest "$registry" "$repo" "$tag" || true)
			if [ -z "$found" ]; then
				fail "$registry/$repo:$tag was not found"
			elif [ "$found" != "$digest" ]; then
				fail "$registry/$repo:$tag gives $found, not the pinned digest"
			else
				ok "$registry/$repo:$tag gives the pinned digest"
			fi
		done

		signer=${SIGNERS[$repo]:-}
		if [ -z "$signer" ]; then
			warn "$repo publishes no signature, so only the tag check applies"
			continue
		fi
		for registry in "${registries[@]}"; do
			ref=$registry/$repo@$digest
			if cosign_verify --certificate-identity-regexp "^https://github.com/$signer/" \
				--certificate-oidc-issuer https://token.actions.githubusercontent.com "$ref" >/dev/null 2>&1; then
				ok "$ref is signed by github.com/$signer"
			else
				fail "$ref has no valid signature from github.com/$signer"
			fi
		done
	done <<<"$pinned"

	if [ "$FAILED" -ne 0 ]; then
		printf '\n  %s✖%s Scanner image pins are not valid\n' "$RED" "$RESET"
		exit 1
	fi
	printf '\n  %s✔%s Scanner image pins are valid\n' "$GREEN" "$RESET"
}

main
