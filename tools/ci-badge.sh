#!/usr/bin/env bash
# The README's CI badge (Carl 2026-12-17): the branch's last finished
# result, and "building" while a run is on, never "cancelled" (a newer push
# cancels a run: concurrency in ci.yml). It is a shields.io endpoint file,
# ci-<branch>.json, on the orphan branch badges (no CI runs there), served
# by raw.githubusercontent.com: shields' endpoint badge refuses github.com
# URLs, release downloads included. The README points
# https://img.shields.io/endpoint at it.
#
#   tools/ci-badge.sh BRANCH building|passing|failing
#
# building keeps the last result in the message ("passing · building"), so
# the badge still says how the branch stands. Needs gh and GH_TOKEN with
# contents: write; GITHUB_REPOSITORY names the repo.
set -euo pipefail
branch=${1:?branch} state=${2:?state}
repo=${GITHUB_REPOSITORY:-IodeSystems/dun}
name="ci-${branch//\//-}.json"
case "$state" in building | passing | failing) ;; *) echo "ci-badge: state is building, passing or failing, not '$state'" >&2; exit 2 ;; esac
api="repos/$repo/contents/$name"

sha=$(gh api "$api?ref=badges" -q .sha 2>/dev/null || true)
last=""
if [ "$state" = building ] && [ -n "$sha" ]; then
	last=$(gh api "$api?ref=badges" -q .content | base64 -d | sed -n 's/.*"message":"\(passing\|failing\).*/\1/p')
fi
case "$state" in
passing) msg=passing color=brightgreen ;;
failing) msg=failing color=red ;;
building)
	case "$last" in
	passing) msg="passing · building" color=brightgreen ;;
	failing) msg="failing · building" color=red ;;
	*) msg=building color=yellow ;;
	esac
	;;
esac

body=$(printf '{"schemaVersion":1,"label":"ci · %s","message":"%s","color":"%s"}\n' "$branch" "$msg" "$color" | base64 -w0)
args=(-X PUT "$api" -f branch=badges -f message="badges: $branch $msg" -f content="$body")
[ -n "$sha" ] && args+=(-f sha="$sha")
gh api "${args[@]}" >/dev/null
echo "ci-badge: $branch: $msg"
