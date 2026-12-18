#!/bin/sh
# No network, credentials, UCI changes or device required.
set -eu
. "$(dirname "$0")/raytone-uplink.init"
current_link=main
usable=other
last=''
failures=0
manual=0
automatic=1
missing=
wired=0
changed=''
transitions=''
logger() { :; }
uci() {
    if [ "${3:-}" = raytone_uplink.main.enabled ]; then printf "%s" "$automatic"; return 0; fi
    if [ "$1" = changes ]; then printf '%s' "$changed"; else echo 'main other third fallback'; fi
}
relay_active() { if [ "$manual" = 0 ]; then printf '%s' "$current_link"; fi; }
relay_wireless_route() { [ "$wired" = 0 ]; }
relay_candidate() { [ "$1" != "$missing" ]; }
relay_link() { [ "$current_link" = "$1" ]; }
relay_internet() { [ "$usable" = "$current_link" ] || [ "$usable" = all ]; }
relay_wait() { relay_link "$1" && relay_internet; }
relay_select() {
    [ "$current_link" = "$1" ] || return 1
    current_link=$2
    transitions="$transitions $current_link"
}
three_checks() { relay_tick; relay_tick; relay_tick; }
assert_is() { [ "$1" = "$2" ] || { echo "expected $1, got $2" >&2; exit 1; }; }
relay_tick; relay_tick
assert_is '' "$transitions"
usable=main; relay_tick
assert_is 0 "$failures"
usable=other; three_checks
assert_is ' other' "$transitions"
usable=all; three_checks
assert_is ' other' "$transitions"
usable=fallback; three_checks
assert_is ' other main third fallback' "$transitions"
usable=none; transitions=''
rc=0; three_checks || rc=$?
assert_is 2 "$rc"
assert_is ' main other third fallback' "$transitions"
transitions=''
automatic=0; three_checks; assert_is '' "$transitions"; automatic=1
wired=1; three_checks
wired=0; changed=yes; three_checks
changed=''; manual=1; three_checks
assert_is '' "$transitions"
manual=0; relay_tick; relay_tick; current_link=other; relay_tick
assert_is '' "$transitions"
assert_is 1 "$failures"
missing=main; usable=third; three_checks
assert_is ' third' "$transitions"
echo 'PASS: threshold, reset, priority, sticky, fallback, restore, WAN, manual edits, deleted profile'
