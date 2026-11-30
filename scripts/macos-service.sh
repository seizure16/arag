#!/bin/sh
# Install and manage Arag in the current macOS graphical login session.
set -eu

[ "$(uname -s)" = Darwin ] || { echo "This service requires macOS." >&2; exit 1; }
label=com.arag.web
domain="gui/$(id -u)"
directory="$HOME/Library/Application Support/arag/service"
plist="$HOME/Library/LaunchAgents/$label.plist"
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

xml_escape() {
    printf '%s' "$1" | sed 's/\&/\&amp;/g; s/</\&lt;/g; s/>/\&gt;/g; s/"/\&quot;/g; s/'"'"'/\&apos;/g'
}

case "${1:-}" in
    install)
        umask 077
        mkdir -p "$directory" "$HOME/Library/LaunchAgents"
        (cd "$root" && go build -trimpath -o "$directory/arag.new" ./cmd/arag)
        binary=$(xml_escape "$directory/arag")
        temporary=$(mktemp "$HOME/Library/LaunchAgents/.arag.XXXXXX")
        trap 'rm -f "$temporary"' EXIT
        cat > "$temporary" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>ProgramArguments</key><array><string>$binary</string><string>-no-browser</string><string>-port</string><string>8484</string><string>-tmdb-keychain</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>30</integer>
<key>LimitLoadToSessionType</key><string>Aqua</string>
<key>StandardOutPath</key><string>/dev/null</string>
<key>StandardErrorPath</key><string>/dev/null</string>
</dict></plist>
EOF
        plutil -lint "$temporary"
        if launchctl print "$domain/$label" >/dev/null 2>&1; then
            launchctl bootout "$domain/$label"
        fi
        mv "$directory/arag.new" "$directory/arag"
        mv "$temporary" "$plist"
        launchctl bootstrap "$domain" "$plist"
        echo "Arag starts at login and is available at http://127.0.0.1:8484"
        ;;
    status) launchctl print "$domain/$label" ;;
    restart) launchctl kickstart -k "$domain/$label" ;;
    configure-tmdb)
        echo "Enter your TMDB API Read Access Token at the hidden password prompt."
        /usr/bin/security add-generic-password -U -a tmdb -s com.arag.tmdb -T /usr/bin/security -w
        if launchctl print "$domain/$label" >/dev/null 2>&1; then
            launchctl kickstart -k "$domain/$label"
        fi
        echo "TMDB token saved in the macOS keychain."
        ;;
    uninstall)
        if launchctl print "$domain/$label" >/dev/null 2>&1; then
            launchctl bootout "$domain/$label"
        fi
        rm -f "$plist" "$directory/arag" "$directory/arag.new"
        echo "Automatic startup removed. Catalog and watched history were preserved."
        ;;
    *) echo "Usage: sh scripts/macos-service.sh install|status|restart|configure-tmdb|uninstall" >&2; exit 1 ;;
esac