#!/bin/sh
set -eu
profile=/etc/apparmor.d/akproxy
if [ -f "$profile" ] && command -v aa-enabled >/dev/null && aa-enabled --quiet; then
    case "$1" in
        configure) apparmor_parser -r "$profile" ;;
        remove) apparmor_parser -R "$profile" ;;
    esac
fi
