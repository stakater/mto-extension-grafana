#!/usr/bin/env bash
# groups.sh EMAIL GROUP[,GROUP...] — set a demo user's groups in Dex, as an
# identity provider's admin would, and restart Dex to load them. The user gets
# the new organizations and roles at the next sign-in. up.sh puts the default
# groups back.
#
#   ./groups.sh eli@demo.local tenant-team-a-editors,tenant-team-b-viewers

# shellcheck source-path=SCRIPTDIR
# shellcheck source=../lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"

[[ $# -eq 2 ]] || die "usage: $0 EMAIL GROUP[,GROUP...]"
CTX=kind-grafana-demo
NS=observability
TIMEOUT=120

one_dex_pod() {
	[[ $(k -n "$NS" get pods -l app=dex -o name | wc -l | tr -d ' ') == 1 ]]
}

# The configuration holds the client secret and the password hashes: it stays
# in variables and files under $WORK, and is never printed.
k -n "$NS" get secret dex-config -o jsonpath='{.data.config\.yaml}' | base64 --decode >"$WORK/config.yaml"
DEX_EMAIL=$1 yq -e '.staticPasswords[] | select(.email == strenv(DEX_EMAIL))' "$WORK/config.yaml" >/dev/null 2>&1 ||
	die "no Dex user $1"
DEX_EMAIL=$1 DEX_GROUPS=$2 yq -i \
	'(.staticPasswords[] | select(.email == strenv(DEX_EMAIL)) | .groups) = (strenv(DEX_GROUPS) | split(","))' \
	"$WORK/config.yaml"
k -n "$NS" create secret generic dex-config --from-file=config.yaml="$WORK/config.yaml" --dry-run=client -o yaml |
	k apply -f - >/dev/null
k -n "$NS" rollout restart deployment/dex >/dev/null
k -n "$NS" rollout status deployment/dex --timeout=120s >/dev/null
# The old pod must be gone too: a sign-in split between two pods fails.
wait_until "one Dex pod" one_dex_pod || die "Dex did not settle to one pod"
ok "$1 now has groups $2; the change applies at the next sign-in"
