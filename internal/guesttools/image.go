package guesttools

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"strconv"
	"strings"
)

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const (
	ToolsVolumeName = "REIMSTOOLS"
	InstallCommand  = "sh /Volumes/REIMSTOOLS/Install-Reims-Tools.command"
)

//go:embed file_sync.sh
var guestFileSync string

//go:embed drop_resolve.js
var guestDropResolveJS string

//go:embed drop_agent.sh
var guestDropAgent string

//go:embed active_window_reporter.js
var guestWindowReporter []byte

//go:embed dns-proxy.pl
var guestDNSProxy []byte

//go:embed Apply-Host-DNS.command
var guestApplyHostDNS []byte

//go:embed Disable-Host-DNS.command
var guestDisableHostDNS []byte

// ProvisionFile describes one pre-staged Guest Tools file to copy into an
// offline provisioning disk without coupling guesttools to a specific OS installer.
type ProvisionFile struct {
	Name string
	Mode uint32
	Data []byte
}

// ToolsProvisionFiles returns the per-VM Guest Tools agent payload files so
// offline macOS provisioning (REIMSPROV) can pre-stage Guest Tools for
// automatic startup on first login once NAT is enabled.
func ToolsProvisionFiles(cfg VMConfig) []ProvisionFile {
	confBytes := []byte(fmt.Sprintf("REIMS_HOST_URL='http://10.0.2.2:%d'\nREIMS_HOST_PORT='%d'\nREIMS_TOKEN=%s\nREIMS_VM=%s\nREIMS_EXPECTED_UUID=%s\n",
		cfg.Port, cfg.Port, shellSingleQuote(cfg.Token), shellSingleQuote(cfg.VMName), shellSingleQuote(cfg.ExpectedUUID)))
	agentBytes := GuestAgentScript()
	dropResolveJS := []byte(strings.ReplaceAll(guestDropResolveJS, "\r\n", "\n"))
	files := []ProvisionFile{
		{Name: "config", Mode: 0o100600, Data: confBytes},
		{Name: "guest-tools.sh", Mode: 0o100755, Data: agentBytes},
		{Name: "drop-resolve.js", Mode: 0o100755, Data: dropResolveJS},
	}
	if len(guestWindowReporter) > 0 {
		files = append(files, ProvisionFile{
			Name: "active-window-reporter.js",
			Mode: 0o100755,
			Data: bytes.ReplaceAll(guestWindowReporter, []byte("\r\n"), []byte("\n")),
		})
	}
	return files
}

// ToolsDiskFile describes one file to place into the read-only REIMSTOOLS
// disk image without coupling guesttools to a specific disk-image format.
type ToolsDiskFile struct {
	Name string
	Mode uint16
	Size int64
	Open func() (io.ReadCloser, error)
}

// ToolsDiskFiles returns the files to package into the read-only REIMSTOOLS
// image: per-VM Bearer token config, POSIX guest agent, and install/pmset/DNS/
// timezone scripts.
func ToolsDiskFiles(cfg VMConfig) []ToolsDiskFile {
	confBytes := []byte(fmt.Sprintf("REIMS_HOST_URL='http://10.0.2.2:%d'\nREIMS_HOST_PORT='%d'\nREIMS_TOKEN=%s\nREIMS_VM=%s\nREIMS_EXPECTED_UUID=%s\n",
		cfg.Port, cfg.Port, shellSingleQuote(cfg.Token), shellSingleQuote(cfg.VMName), shellSingleQuote(cfg.ExpectedUUID)))
	agentBytes := GuestAgentScript()
	dropResolveJS := strings.ReplaceAll(guestDropResolveJS, "\r\n", "\n")
	installBytes := GuestInstallScript()
	uninstallBytes := GuestUninstallScript()
	pmsetBytes := GuestPmsetScript()

	files := []ToolsDiskFile{
		{
			Name: "config",
			Mode: 0o100600,
			Size: int64(len(confBytes)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(confBytes)), nil },
		},
		{
			Name: "drop-resolve.js",
			Mode: 0o100755,
			Size: int64(len(dropResolveJS)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(dropResolveJS)), nil },
		},
		{
			Name: "guest-tools.sh",
			Mode: 0o100755,
			Size: int64(len(agentBytes)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(agentBytes)), nil },
		},
		{
			Name: "Install-Reims-Tools.command",
			Mode: 0o100755,
			Size: int64(len(installBytes)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(installBytes)), nil },
		},
		{
			Name: "Uninstall-Reims-Tools.command",
			Mode: 0o100755,
			Size: int64(len(uninstallBytes)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(uninstallBytes)), nil },
		},
		{
			Name: "Apply-Prevent-Sleep-pmset.command",
			Mode: 0o100755,
			Size: int64(len(pmsetBytes)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(pmsetBytes)), nil },
		},
		{
			Name: "set-timezone.sh",
			Mode: 0o100755,
			Size: int64(len(guestTimezoneHelper)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(guestTimezoneHelper)), nil },
		},
		{
			Name: "Apply-Timezone.command",
			Mode: 0o100755,
			Size: int64(len(guestApplyTimezone)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(guestApplyTimezone)), nil },
		},
	}
	for _, script := range []struct {
		name string
		data []byte
	}{
		{"dns-proxy.pl", guestDNSProxy},
		{"Apply-Host-DNS.command", guestApplyHostDNS},
		{"Disable-Host-DNS.command", guestDisableHostDNS},
		{"active-window-reporter.js", guestWindowReporter},
	} {
		// The Windows checkout may have CRLF line endings.
		data := bytes.ReplaceAll(script.data, []byte("\r\n"), []byte("\n"))
		files = append(files, ToolsDiskFile{
			Name: script.name,
			Mode: 0o100755,
			Size: int64(len(data)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil },
		})
	}
	return files
}

// GuestAgentScript returns the stock-macOS POSIX shell daemon handling
// clipboard sync, WebDAV and fallback folder shares, read-only host drive
// mounts, caffeinate prevent-sleep, and timezone sync.
func GuestAgentScript() []byte {
	return []byte(`#!/bin/sh
# Reims Guest Tools agent: clipboard, WebDAV shares, read-only Windows drives, prevent-sleep, timezone sync.
set -u

# Force UTF-8 for macOS pbpaste/pbcopy under launchd (otherwise Simplified
# Chinese macOS defaults __CF_USER_TEXT_ENCODING to GB18030/GBK, causing
# mojibake when decoded as UTF-8 on Windows).
export LANG="en_US.UTF-8"
export LC_ALL="en_US.UTF-8"
export __CF_USER_TEXT_ENCODING="0x$(printf '%X' "$(id -u)"):0x08000100:0x08000100"

APP_DIR="$HOME/Library/Application Support/ReimsGuestTools"
CONF="$APP_DIR/config"
SHARE_SYNC="$HOME/ReimsShare"
SHARE_MOUNT="$HOME/ReimsShareMount"
DROP_MOUNT="$HOME/Library/Caches/ReimsDropMount"
DROP_CACHE="$HOME/Library/Caches/ReimsDropCache"
CLIP_CACHE="$APP_DIR/clipboard-files"
DRIVE_MOUNT_ROOT="$HOME/ReimsWindowsDrives"
FOLDER_MOUNT_ROOT="$HOME/ReimsSharedFolders"
FOLDER_MODE_DIR="$APP_DIR/folder_modes"
FOLDER_DESKTOP_LINK="$HOME/Desktop/ReimsSharedFolders"
DESKTOP_LINK="$HOME/Desktop/ReimsShare"
TMP_DIR="$APP_DIR/tmp"
INJECT_LOCK="$TMP_DIR/injecting"
DROP_INJECT_LOCK="$TMP_DIR/drop-injecting"
CLIP_LOCK="$TMP_DIR/clip.lock"
mkdir -p "$APP_DIR" "$SHARE_SYNC" "$SHARE_MOUNT" "$DRIVE_MOUNT_ROOT" "$TMP_DIR" "$DROP_MOUNT"
rm -f "$INJECT_LOCK" "$INJECT_LOCK.completed" "${DROP_INJECT_LOCK:-}" "$TMP_DIR/clip_file_config" 2>/dev/null || true
rm -rf "$CLIP_LOCK" "$CLIP_LOCK".reaping.* 2>/dev/null || true

CAFFEINATE_PID=""
TEXT_INPUT_PID=""
DROP_EVENTS_PID=""
CLIPBOARD_PID=""
WINDOW_REPORTER_PID=""
window_report_generation=""
FILE_SYNC_PID=""
FILE_SYNC_DONE="$TMP_DIR/file-sync.done"
` + guestTimezoneAgent + guestTimezoneConfig + guestEnvGuardAgent + `

stop_window_reporter() {
    if [ -n "${WINDOW_REPORTER_PID:-}" ]; then
        kill "$WINDOW_REPORTER_PID" 2>/dev/null || true
        wait "$WINDOW_REPORTER_PID" 2>/dev/null || true
    fi
    WINDOW_REPORTER_PID=""
    window_report_generation=""
}

cleanup() {
    if [ -n "${FILE_SYNC_PID:-}" ]; then
        if [ ! -f "$FILE_SYNC_DONE" ]; then
            pkill -P "$FILE_SYNC_PID" 2>/dev/null || true
            kill "$FILE_SYNC_PID" 2>/dev/null || true
        fi
        wait "$FILE_SYNC_PID" 2>/dev/null || true
    fi
    if [ -n "$CAFFEINATE_PID" ]; then
        kill "$CAFFEINATE_PID" 2>/dev/null || true
    fi
    if [ -n "${DROP_EVENTS_PID:-}" ]; then
        kill "$DROP_EVENTS_PID" 2>/dev/null || true
    fi
    if [ -n "$TEXT_INPUT_PID" ]; then
        kill "$TEXT_INPUT_PID" 2>/dev/null || true
    fi
    if [ -n "$CLIPBOARD_PID" ]; then
        kill "$CLIPBOARD_PID" 2>/dev/null || true
    fi
    stop_window_reporter
    if [ -n "${SHARE_PROBE_PID:-}" ]; then
        kill "$SHARE_PROBE_PID" 2>/dev/null || true
    fi
    rm -f "$INJECT_LOCK" "$INJECT_LOCK.completed" "${DROP_INJECT_LOCK:-}" \
        ${FILE_SYNC_DONE:+"$FILE_SYNC_DONE"} ${TMP_DIR:+"$TMP_DIR/sync-download.part"} 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 0' INT TERM

` + guestIdentityHelpers + `

load_conf() {
    if [ -f "/Volumes/REIMSTOOLS/config" ] &&
        { [ ! -f "$CONF" ] || same_guest_identity "$CONF" "/Volumes/REIMSTOOLS/config"; }; then
        if conf_tmp=$(mktemp "$TMP_DIR/config.XXXXXX"); then
            if ! cp "/Volumes/REIMSTOOLS/config" "$conf_tmp" || ! mv -f "$conf_tmp" "$CONF"; then
                rm -f "$conf_tmp"
            fi
        fi
    fi
    if [ -f "$CONF" ]; then
        # shellcheck disable=SC1090
        . "$CONF"
    fi
}

REIMS_HOST_URL=""
REIMS_HOST_PORT=""
REIMS_TOKEN=""
REIMS_VM=""
load_conf

` + guestURLencode + `

hash_file() {
    shasum -a 256 "$1" 2>/dev/null | awk '{print $1}'
}

hash_png_file() {
    # Matches server payloadHash(ClipPNG): sha256("png:" + bytes)
    { printf 'png:'; cat "$1"; } | shasum -a 256 2>/dev/null | awk '{print $1}'
}

hash_files_file() {
    { printf 'files:'; cat "$1"; } | shasum -a 256 2>/dev/null | awk '{print $1}'
}

update_desktop_link() {
    target="$1"
    if [ -L "$DESKTOP_LINK" ]; then
        cur=$(readlink "$DESKTOP_LINK" 2>/dev/null || true)
        [ "$cur" = "$target" ] && return 0
        rm -f "$DESKTOP_LINK" 2>/dev/null || true
    elif [ -e "$DESKTOP_LINK" ]; then
        return 0
    fi
    ln -s "$target" "$DESKTOP_LINK" 2>/dev/null || true
}

mount_mode="sync"
share_mount_failed="0"
share_probe_failures=0
share_unresponsive_logged="0"
SHARE_PROBE_PID=""
SHARE_PROBE_RESULT="$TMP_DIR/share-probe"

# Reading a dead WebDAV mount can block in the kernel. The probe runs in the
# background so it delays the main loop by at most three seconds.
probe_share_mount() {
    if [ -z "$SHARE_PROBE_PID" ]; then
        rm -f "$SHARE_PROBE_RESULT"
        (
            trap - EXIT INT TERM
            probe_result=failed
            ls "$SHARE_MOUNT" >/dev/null 2>&1 && probe_result=ok
            printf '%s\n' "$probe_result" > "$SHARE_PROBE_RESULT"
        ) &
        SHARE_PROBE_PID=$!
    fi
    probe_polls=0
    while [ ! -s "$SHARE_PROBE_RESULT" ]; do
        [ "$probe_polls" -lt 30 ] || return 1
        probe_polls=$((probe_polls + 1))
        sleep 0.1
    done
    wait "$SHARE_PROBE_PID" 2>/dev/null || true
    SHARE_PROBE_PID=""
    probe_result=$(cat "$SHARE_PROBE_RESULT" 2>/dev/null || true)
    rm -f "$SHARE_PROBE_RESULT"
    [ "$probe_result" = ok ]
}

discard_share_probe() {
    if [ -n "$SHARE_PROBE_PID" ]; then
        kill "$SHARE_PROBE_PID" 2>/dev/null || true
        SHARE_PROBE_PID=""
    fi
    rm -f "$SHARE_PROBE_RESULT"
}

share_host_reachable() {
    curl -fsS -m 3 -o /dev/null -H "Authorization: Bearer $REIMS_TOKEN" "$REIMS_HOST_URL/v1/config" 2>/dev/null
}

ensure_webdav_mount() {
    [ -n "$REIMS_HOST_URL" ] && [ -n "$REIMS_TOKEN" ] && [ -n "$REIMS_VM" ] || return 0
    share_route="/dav/$(urlencode "$REIMS_VM")/"
    case "$(reims_dav_mount_match "$SHARE_MOUNT" "$share_route")" in
        exact)
            if probe_share_mount; then
                share_mount_failed="0"
                share_probe_failures=0
                share_unresponsive_logged="0"
            else
                share_probe_failures=$((share_probe_failures + 1))
            fi
            # Remounting cannot help while the host is down, and a forced
            # unmount would drop writes the mount may still deliver.
            if [ "$share_probe_failures" -lt 3 ] || ! share_host_reachable; then
                mount_mode="webdav"
                update_desktop_link "$SHARE_MOUNT"
                return 0
            fi
            if [ "$share_unresponsive_logged" = "0" ]; then
                printf 'ReimsShare: WebDAV mount is unresponsive\n' >&2
                share_unresponsive_logged="1"
            fi
            discard_share_probe
            umount -f "$SHARE_MOUNT" >/dev/null 2>&1 || true
            ;;
        stale)
            discard_share_probe
            share_probe_failures=0
            unmount_shared_folder "$SHARE_MOUNT" || umount -f "$SHARE_MOUNT" >/dev/null 2>&1 || true
            ;;
        *)
            share_probe_failures=0
            ;;
    esac

    if [ -L "$SHARE_MOUNT" ] || is_drive_mounted "$SHARE_MOUNT" ||
       ! command -v mount_webdav >/dev/null 2>&1 || ! mkdir -p "$SHARE_MOUNT" 2>/dev/null; then
        mount_mode="sync"
        update_desktop_link "$SHARE_SYNC"
        return 0
    fi
    dav_url="${REIMS_HOST_URL%/}$share_route"
    share_exit=0
    share_error=$(mount_authenticated_webdav -v "ReimsShare" "$dav_url" "$SHARE_MOUNT" 2>&1 >/dev/null) || share_exit=$?
    if [ "$share_exit" -eq 0 ]; then
        share_mount_failed="0"
        share_probe_failures=0
        share_unresponsive_logged="0"
        mount_mode="webdav"
        update_desktop_link "$SHARE_MOUNT"
    else
        if [ "$share_mount_failed" = "0" ]; then
            printf 'ReimsShare: mount failed (exit %s)\n' "$share_exit" >&2
            [ -z "$share_error" ] || printf '%s\n' "$share_error" >&2
            share_mount_failed="1"
        fi
        mount_mode="sync"
        update_desktop_link "$SHARE_SYNC"
    fi
}

sleep_active="false"
drive_mount_failures=""
previous_desired_drives=""

` + folderMountHelpers + `

mount_authenticated_webdav() (
    token_length=$(LC_ALL=C printf '%s' "$REIMS_TOKEN" | wc -c | tr -d '[:space:]')
    if [ "$token_length" -eq 0 ] || [ "$token_length" -gt 255 ]; then
        printf 'Invalid WebDAV credential length\n' >&2
        return 1
    fi
    # Use the credential descriptor accepted by Apple's WebDAV NetFS helper.
    # Each field has a 32-bit big-endian length: user, password, proxy
    # user, proxy password, then TLS properties. The descriptor must be seekable;
    # opening fd 3 read-only and writing via fd 4 keeps fd 3 positioned at offset 0.
    auth_file=$(mktemp "$TMP_DIR/webdav-auth.XXXXXX") || return 1
    trap 'rm -f "$auth_file"' EXIT
    {
        rm -f "$auth_file" || return 1
        printf '\000\000\000\005reims' >&4 || return 1
        printf '\000\000\000%b%s' "\\0$(printf '%03o' "$token_length")" "$REIMS_TOKEN" >&4 || return 1
        printf '\000\000\000\000\000\000\000\000\000\000\000\000' >&4 || return 1
        exec 4>&-
        exec mount_webdav -a 3 -S "$@"
    } 3<"$auth_file" 4>"$auth_file"
)

ensure_drop_webdav_mount() {
    [ -n "$REIMS_HOST_URL" ] && [ -n "$REIMS_TOKEN" ] && [ -n "$REIMS_VM" ] || return 0
    if is_reims_dav_mounted "$DROP_MOUNT" "/dav-drop/$(urlencode "$REIMS_VM")/"; then
        [ ! -f "$TMP_DIR/drop_mount_denied" ] || return 0
        mount 2>/dev/null | awk -v mp="$DROP_MOUNT" '
            index($0, " on " mp " (") && /[(,] *nobrowse *[,)]/ { found=1 }
            END { exit !found }' || return 0
        unmount_shared_folder "$DROP_MOUNT" >/dev/null 2>&1 || return 0
    fi
    if [ -L "$DROP_MOUNT" ] || is_drive_mounted "$DROP_MOUNT" || ! command -v mount_webdav >/dev/null 2>&1; then
        return 0
    fi
    mkdir -p "$DROP_MOUNT" 2>/dev/null || return 0
    drop_dav_url="${REIMS_HOST_URL%/}/dav-drop/$(urlencode "$REIMS_VM")/"
    mount_authenticated_webdav -o rdonly -v "ReimsDrop" "$drop_dav_url" "$DROP_MOUNT" >/dev/null 2>&1 || true
}

mount_drive_readonly() (
    drive="$1"
    target="$2"
    if [ -z "$REIMS_VM" ]; then
        printf 'Missing VM name for WebDAV drive mount\n' >&2
        return 1
    fi
    if [ -L "$DRIVE_MOUNT_ROOT" ]; then
        printf 'Drive mount root is a symbolic link: %s\n' "$DRIVE_MOUNT_ROOT" >&2
        return 1
    fi
    if [ -L "$target" ]; then
        printf 'Mount point is a symbolic link: %s\n' "$target" >&2
        return 1
    fi
    mkdir -p "$target" || return 1
    dav_url="${REIMS_HOST_URL%/}/dav/$(urlencode "$REIMS_VM")/drives/$drive/"
    mount_authenticated_webdav -o rdonly -v "Windows $drive" "$dav_url" "$target"
)

mount_drive() {
    letter="$1"
    mount_point="$DRIVE_MOUNT_ROOT/$letter"
    case "$(drive_mount_type "$mount_point")" in
        webdav)
            is_reims_dav_mounted "$mount_point" "/dav/$(urlencode "$REIMS_VM")/drives/$letter/" || return 0
            ;;
        "")
            if [ -d "$mount_point" ] && [ ! -L "$mount_point" ]; then
                drive_contents=$(ls -A "$mount_point") || return 0
                [ -z "$drive_contents" ] || return 0
            fi
            mount_output=$(mount_drive_readonly "$letter" "$mount_point" 2>&1) || {
                mount_status=$?
                case "$drive_mount_failures" in
                    *"$letter"*) ;;
                    *)
                        printf 'Windows drive %s: mount failed (exit %s)\n' "$letter" "$mount_status" >&2
                        [ -z "$mount_output" ] || printf '%s\n' "$mount_output" >&2
                        drive_mount_failures="$drive_mount_failures$letter"
                        ;;
                esac
                return 0
            }
            ;;
        *) return 0 ;;
    esac
    case "$drive_mount_failures" in
        *"$letter"*) drive_mount_failures=$(printf '%s' "$drive_mount_failures" | tr -d "$letter") ;;
    esac
    link="$HOME/Desktop/Windows $letter"
    if [ ! -L "$link" ] && [ ! -e "$link" ]; then
        ln -s "$mount_point" "$link" 2>/dev/null || true
    fi
}

sync_drive_mounts() {
    cfg_json="$1"
    desired=$(printf '%s\n' "$cfg_json" | \
        sed -n 's/.*"shared_drives"[[:space:]]*:[[:space:]]*\[\([^]]*\)\].*/\1/p' | \
        tr ',' '\n' | sed -n 's/^[[:space:]]*"\([A-Z]\)"[[:space:]]*$/\1/p' | tr '\n' ' ')
    if [ "$desired" != "$previous_desired_drives" ]; then
        previous_desired_drives="$desired"
        drive_mount_failures=""
    fi
    unmount_unused_drives "$desired"
    for letter in $desired; do
        mount_drive "$letter"
    done
}

mount_shared_folder() {
    folder_point="$FOLDER_MOUNT_ROOT/$1"
    folder_state="$FOLDER_MODE_DIR/$1"
    [ ! -L "$FOLDER_MOUNT_ROOT" ] && [ ! -L "$folder_point" ] || return 0
    folder_mode=$(cat "$folder_state" 2>/dev/null || true)
    folder_keep=""
    case "$folder_mode" in *'|keep') folder_keep='|keep' ;; esac
    folder_route="/dav-folders/$(urlencode "$REIMS_VM")/$1/"
    if is_drive_mounted "$folder_point"; then
        is_reims_dav_mounted "$folder_point" "$folder_route" || return 0
        [ "$folder_mode" = "$2|$3$folder_keep" ] && return 0
        unmount_shared_folder "$folder_point" || return 0
    elif [ -d "$folder_point" ] && [ ! -f "$folder_state" ]; then
        folder_keep='|keep'
    fi
    if [ -d "$folder_point" ]; then
        folder_contents=$(ls -A "$folder_point") || return 0
        [ -z "$folder_contents" ] || return 0
    fi
    command -v mount_webdav >/dev/null 2>&1 || return 0
    folder_url="${REIMS_HOST_URL%/}$folder_route"
    mkdir -p "$FOLDER_MODE_DIR" || return 0
    if [ ! -d "$FOLDER_MOUNT_ROOT" ]; then
        mkdir "$FOLDER_MOUNT_ROOT" || return 0
        : > "$FOLDER_MODE_DIR/.mount_root" || return 0
    fi
    folder_created=0
    if [ ! -d "$folder_point" ]; then
        mkdir "$folder_point" || return 0
        folder_created=1
    fi
    if {
        if [ "$2" = ro ]; then
            mount_authenticated_webdav -o rdonly -v "$4" "$folder_url" "$folder_point"
        else
            mount_authenticated_webdav -v "$4" "$folder_url" "$folder_point"
        fi
    } >/dev/null 2>&1; then
        printf '%s|%s%s\n' "$2" "$3" "$folder_keep" > "$folder_state"
    elif [ "$folder_created" = 1 ]; then
        rmdir "$folder_point" 2>/dev/null || true
    fi
}

sync_folder_mounts() {
    [ ! -L "$FOLDER_MOUNT_ROOT" ] || return 0
    if [ "$1" = 0 ] && ! has_folder_mounts && ! owns_folder_link; then
        for folder_state in "$FOLDER_MODE_DIR"/*; do
            [ ! -f "$folder_state" ] || break
        done
        [ -f "$folder_state" ] || return 0
    fi
    folders_response=$(curl -sS --max-time 8 -H "Authorization: Bearer $REIMS_TOKEN" \
        -w '\n%{http_code}' "$REIMS_HOST_URL/v1/folders") || return 0
    folders_newline='
'
    [ "${folders_response##*"$folders_newline"}" = 200 ] || return 0
    folders_desired=""
    while IFS='|' read -r id mode gen name; do
        case "$id" in
            ""|[!a-z0-9]*|*[!a-z0-9_-]*) continue ;;
        esac
        case "$mode" in
            ro|rw) ;;
            *) continue ;;
        esac
        folders_desired="$folders_desired $id"
        mount_shared_folder "$id" "$mode" "$gen" "$name"
    done <<EOF
${folders_response%"$folders_newline"*}
EOF
    for folder_point in "$FOLDER_MOUNT_ROOT"/*; do
        [ -d "$folder_point" ] && [ ! -L "$folder_point" ] || continue
        folder_id=${folder_point##*/}
        case " $folders_desired " in
            *" $folder_id "*) ;;
            *)
                if owns_folder_mount_point "$folder_point" && unmount_folder_point "$folder_point"; then
                    rm -f "$FOLDER_MODE_DIR/$folder_id"
                fi
                ;;
        esac
    done
    for folder_state in "$FOLDER_MODE_DIR"/*; do
        [ -f "$folder_state" ] || continue
        folder_id=${folder_state##*/}
        case " $folders_desired " in
            *" $folder_id "*) ;;
            *)
                if ! is_drive_mounted "$FOLDER_MOUNT_ROOT/$folder_id"; then
                    rm -f "$folder_state"
                fi
                ;;
        esac
    done
    if has_folder_mounts; then
        if [ ! -e "$FOLDER_DESKTOP_LINK" ] && [ ! -L "$FOLDER_DESKTOP_LINK" ]; then
            ln -s "$FOLDER_MOUNT_ROOT" "$FOLDER_DESKTOP_LINK" 2>/dev/null || true
        fi
    elif owns_folder_link; then
        rm -f "$FOLDER_DESKTOP_LINK"
    fi
}

sync_window_reporter() {
    requested_generation=$(printf '%s\n' "$1" | sed -n 's/.*"window_report_generation"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
    case "$requested_generation" in
        ''|0)
            stop_window_reporter
            return
            ;;
    esac
    if [ "$requested_generation" = "${window_report_generation:-}" ] &&
        [ -n "${WINDOW_REPORTER_PID:-}" ] && kill -0 "$WINDOW_REPORTER_PID" 2>/dev/null; then
        return
    fi
    stop_window_reporter
    [ -f "$APP_DIR/active-window-reporter.js" ] || return 0
    REIMS_HOST_URL="$REIMS_HOST_URL" REIMS_TOKEN="$REIMS_TOKEN" /usr/bin/osascript -l JavaScript \
        "$APP_DIR/active-window-reporter.js" "$requested_generation" >/dev/null 2>&1 &
    WINDOW_REPORTER_PID=$!
    window_report_generation="$requested_generation"
}

apply_host_config() {
    [ -n "$REIMS_HOST_URL" ] && [ -n "$REIMS_TOKEN" ] || return 0
    cfg_json=$(curl -fsS -m 3 -H "Authorization: Bearer $REIMS_TOKEN" "$REIMS_HOST_URL/v1/config" 2>/dev/null || true)
    sync_window_reporter "$cfg_json"
    [ -n "$cfg_json" ] || return 0
    if printf '%s' "$cfg_json" | grep -q '"clipboard_enabled"[[:space:]]*:[[:space:]]*false'; then
        clip_enabled="0"
    else
        clip_enabled="1"
    fi
    printf '%s\n' "$clip_enabled" > "$TMP_DIR/clip_enabled.tmp" &&
        mv -f "$TMP_DIR/clip_enabled.tmp" "$TMP_DIR/clip_enabled"
    archive_bytes=0
    upload_files=0
    if [ "$clip_enabled" = 1 ] &&
        printf '%s' "$cfg_json" | grep -q '"clipboard_sync_files"[[:space:]]*:[[:space:]]*true'; then
        max_bytes=$(printf '%s\n' "$cfg_json" | sed -n 's/.*"clipboard_max_file_bytes"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
        case "$max_bytes" in
            ''|*[!0-9]*|0*) ;;
            *) if [ "${#max_bytes}" -le 9 ] && [ "$max_bytes" -le 536870912 ]; then archive_bytes=$max_bytes; fi ;;
        esac
        if printf '%s' "$cfg_json" | grep -q '"clipboard_upload_files"[[:space:]]*:[[:space:]]*true'; then
            upload_files=1
        fi
    fi
    printf '%s %s\n' "$upload_files" "$archive_bytes" > "$TMP_DIR/clip_file_config.tmp" &&
        mv -f "$TMP_DIR/clip_file_config.tmp" "$TMP_DIR/clip_file_config"
    sync_drive_mounts "$cfg_json"
    folders_count=$(printf '%s\n' "$cfg_json" | sed -n 's/.*"shared_folders_count"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
    sync_folder_mounts "${folders_count:-0}"
    sync_timezone "$cfg_json"; if command -v sync_env_align >/dev/null 2>&1; then sync_env_align "$cfg_json"; fi
    if printf '%s' "$cfg_json" | grep -q '"prevent_sleep"[[:space:]]*:[[:space:]]*true'; then
        if [ -z "$CAFFEINATE_PID" ] || ! kill -0 "$CAFFEINATE_PID" 2>/dev/null; then
            if command -v caffeinate >/dev/null 2>&1; then
                caffeinate -dims >/dev/null 2>&1 &
                CAFFEINATE_PID=$!
            fi
        fi
        if [ -n "$CAFFEINATE_PID" ] && kill -0 "$CAFFEINATE_PID" 2>/dev/null; then
            sleep_active="true"
        else
            sleep_active="false"
        fi
    else
        if [ -n "$CAFFEINATE_PID" ]; then
            kill "$CAFFEINATE_PID" 2>/dev/null || true
            CAFFEINATE_PID=""
        fi
        sleep_active="false"
    fi
}

report_status() {
    [ -n "$REIMS_HOST_URL" ] && [ -n "$REIMS_TOKEN" ] || return 0
    drop_mount_denied=false
    if [ -n "${TMP_DIR:-}" ] && [ -f "$TMP_DIR/drop_mount_denied" ]; then
        if drop_webdav_mounted && drop_mount_readable; then
            rm -f "$TMP_DIR/drop_mount_denied" || true
        fi
        [ ! -f "$TMP_DIR/drop_mount_denied" ] || drop_mount_denied=true
    fi
    host_dns_active=false
    host_dns_config_stale=false
    dns_plist=/Library/LaunchDaemons/com.reimsgo.dns-proxy.plist
    if [ -f "$dns_plist" ]; then
        if launchctl print system/com.reimsgo.dns-proxy 2>/dev/null | grep -q 'state = running'; then
            host_dns_active=true
        fi
        dns_port=$(/usr/libexec/PlistBuddy -c 'Print :EnvironmentVariables:REIMS_HOST_PORT' "$dns_plist" 2>/dev/null || true)
        dns_token_sha=$(/usr/libexec/PlistBuddy -c 'Print :EnvironmentVariables:REIMS_TOKEN_SHA256' "$dns_plist" 2>/dev/null || true)
        cur_token_sha=$(printf '%s' "$REIMS_TOKEN" | /usr/bin/shasum -a 256 2>/dev/null | awk '{print $1}' || true)
        if [ "$host_dns_active" != true ] || [ "$dns_port" != "$REIMS_HOST_PORT" ] || [ "$dns_token_sha" != "$cur_token_sha" ]; then
            host_dns_config_stale=true
        fi
    fi
    timezone_applied=$(current_timezone)
    if curl -fsS -m "${1:-3}" -X POST \
        -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "Content-Type: application/json" \
        -d "{\"mount_mode\":\"$mount_mode\",\"sleep_active\":$sleep_active,\"agent_version\":` + strconv.Itoa(CurrentAgentVersion) + `,\"timezone_applied\":\"$timezone_applied\",\"timezone_helper_ready\":$timezone_helper_ready,\"timezone_error\":\"$timezone_error\",\"host_dns_active\":$host_dns_active,\"host_dns_config_stale\":$host_dns_config_stale,\"drop_mount_denied\":$drop_mount_denied}" \
        "$REIMS_HOST_URL/v1/status" >/dev/null 2>&1; then
        reported_drop_mount_denied="$drop_mount_denied"
    fi
}

read_local_clipboard() {
    out_file="$1"
    read_failed=0
    if ! cinfo=$(osascript -e 'clipboard info' 2>/dev/null); then
        echo "error"
        return 0
    fi
    case "$cinfo" in
        *furl*|*NSFilenamesPboardType*)
            if [ -z "${APP_DIR:-}" ] || [ ! -f "$APP_DIR/drop-resolve.js" ]; then
                echo "empty"
            elif osascript -l JavaScript "$APP_DIR/drop-resolve.js" read-clip-files >"$out_file" 2>/dev/null && [ -s "$out_file" ]; then
                echo "files"
            else
                echo "error"
            fi
            return 0
            ;;
        *utf8*|*"Unicode text"*|*string*)
            if ! pbpaste >"$out_file" 2>/dev/null; then
                echo "error"
                return 0
            elif [ -s "$out_file" ]; then
                echo "text"
                return 0
            fi
            ;;
        *PNGf*|*TIFF*) ;;
        *)
            # Without a recognized text flavor, pbpaste can fall back to RTF or EPS.
            if pbpaste >/dev/null 2>&1; then
                echo "empty"
            else
                echo "error"
            fi
            return 0
            ;;
    esac
    case "$cinfo" in
        *PNGf*)
            rm -f "$out_file"
            if osascript -e "set fp to open for access POSIX file \"$out_file\" with write permission" \
                         -e "set eof fp to 0" \
                         -e "write (the clipboard as «class PNGf») to fp" \
                         -e "close access fp" >/dev/null 2>&1 && [ -s "$out_file" ]; then
                echo "png"
                return 0
            fi
            read_failed=1
            ;;
    esac
    case "$cinfo" in
        *TIFF*)
            tiff_tmp="$out_file.tiff"
            rm -f "$tiff_tmp" "$out_file"
            if osascript -e "set fp to open for access POSIX file \"$tiff_tmp\" with write permission" \
                         -e "set eof fp to 0" \
                         -e "write (the clipboard as TIFF picture) to fp" \
                         -e "close access fp" >/dev/null 2>&1 && [ -s "$tiff_tmp" ]; then
                if [ "${2:-}" = "keep_tiff" ]; then
                    if mv -f "$tiff_tmp" "$out_file"; then
                        echo "tiff"
                        return 0
                    fi
                elif sips -s format png "$tiff_tmp" --out "$out_file" >/dev/null 2>&1 && [ -s "$out_file" ]; then
                    rm -f "$tiff_tmp"
                    echo "png"
                    return 0
                fi
            fi
            rm -f "$tiff_tmp"
            read_failed=1
            ;;
    esac
    if [ "$read_failed" = 1 ]; then
        echo "error"
    else
        echo "empty"
    fi
}

read_clipboard_change_count() {
    clip_cc=$(osascript -l JavaScript -e 'ObjC.import("AppKit"); $.NSPasteboard.generalPasteboard.changeCount' 2>/dev/null) || clip_cc=""
    case "$clip_cc" in ""|*[!0-9]*) clip_cc="" ;; esac
}

write_local_png() {
    osascript -e "set the clipboard to (read (POSIX file \"$1\") as «class PNGf»)" >/dev/null 2>&1
}

write_local_files() (
    [ -n "${DROP_MOUNT:-}" ] && [ -n "${APP_DIR:-}" ] && [ -f "$APP_DIR/drop-resolve.js" ] || return 2
    [ -n "${REIMS_VM:-}" ] || return 2
    route="/dav-drop/$(urlencode "$REIMS_VM")/"
    for attempt in first retry; do
        if ! is_reims_dav_mounted "$DROP_MOUNT" "$route"; then
            ensure_drop_webdav_mount && is_reims_dav_mounted "$DROP_MOUNT" "$route" || return 2
        fi
        clipboard_poll_interrupted && return 1
        res=$(osascript -l JavaScript "$APP_DIR/drop-resolve.js" write-clip-files "$1" "$DROP_MOUNT" "$2" 2>/dev/null) || return 1
        case "$res" in
            ok) return 0 ;;
            unreadable) return 2 ;;
            denied) return 3 ;;
            remount) ;;
            *) return 1 ;;
        esac
        [ "$attempt" = first ] && is_reims_dav_mounted "$DROP_MOUNT" "$route" &&
            unmount_shared_folder "$DROP_MOUNT" >/dev/null 2>&1 || return 2
    done
    return 2
)

read_clip_file_config() {
    upload_files=0
    archive_bytes=0
    if [ -f "$TMP_DIR/clip_file_config" ]; then
        read -r upload_files archive_bytes < "$TMP_DIR/clip_file_config" || archive_bytes=0
    fi
    case "$archive_bytes" in ''|*[!0-9]*|0*) archive_bytes=0 ;; esac
    if [ "${#archive_bytes}" -gt 9 ] || [ "$archive_bytes" -gt 536870912 ]; then archive_bytes=0; fi
}

prune_clip_cache() {
    [ -n "${CLIP_CACHE:-}" ] && [ -d "$CLIP_CACHE" ] && [ ! -L "$CLIP_CACHE" ] || return 0
    ls -1dt "$CLIP_CACHE"/clip-[0-9a-f]* 2>/dev/null |
        sed -n '4,$p' |
        while IFS= read -r old_batch; do
            [ "$old_batch" = "$CLIP_CACHE/$1" ] || rm -rf "$old_batch"
        done
}

stage_clip_archive() (
    [ -n "${CLIP_CACHE:-}" ] && [ -n "${APP_DIR:-}" ] && [ -f "$APP_DIR/drop-resolve.js" ] || return 1
    umask 077
    [ ! -L "$CLIP_CACHE" ] && mkdir -p "$CLIP_CACHE" || return 1
    drop_id=$(osascript -l JavaScript "$APP_DIR/drop-resolve.js" clip-manifest-id "$1" 2>/dev/null) || return 1
    case "$drop_id" in clip-*) ;; *) return 1 ;; esac
    case "${drop_id#clip-}" in ''|*[!0-9a-f]*) return 1 ;; esac
    [ "${#drop_id}" -eq 21 ] || return 1
    cache_dir="$CLIP_CACHE/$drop_id"
    [ ! -L "$cache_dir" ] || return 1
    if [ -d "$cache_dir" ]; then
        touch "$cache_dir" || return 1
        printf '%s\n' "$drop_id"
        return 0
    fi

    stage=$(mktemp -d "$CLIP_CACHE/stage.XXXXXX") || return 1
    trap 'rm -rf "$stage"' EXIT
    trap 'exit 1' INT TERM
    mkdir "$stage/files" || return 1
    max_wire=$(($2 + 4194304))
    code=$(
        ulimit -f "$((max_wire / 512))" || exit 1
        curl -sS -m 15 --max-filesize "$max_wire" -o "$stage/archive.tar" -w '%{http_code}' \
            -H "Authorization: Bearer $REIMS_TOKEN" \
            "$REIMS_HOST_URL/v1/clipboard?format=tar&drop_id=$drop_id" 2>/dev/null
    ) || return 1
    [ "$code" = 200 ] && [ -s "$stage/archive.tar" ] || return 1
    # The host writes an uncompressed ustar/pax archive. Verify the entry types
    # and manifest before extracting regular files/directories into a private directory.
    [ "$(dd if="$stage/archive.tar" bs=1 skip=257 count=5 2>/dev/null)" = ustar ] || return 1
    (ulimit -f 32768 && tar -tvf "$stage/archive.tar") >"$stage/types" 2>/dev/null || return 1
    awk -v max="$2" '
        !/^[-d]/ || NR > 2000 { exit 1 }
        /^-/ {
            size = $4 ~ /^[0-9][0-9][0-9][0-9]-/ ? $3 : $5
            if (size !~ /^[0-9]+$/) exit 1
            total += size
            if (total > max) exit 1
        }
    ' "$stage/types" || return 1
    (ulimit -f 32768 && tar -tf "$stage/archive.tar") >"$stage/entries" 2>/dev/null || return 1
    [ "$(osascript -l JavaScript "$APP_DIR/drop-resolve.js" validate-clip-archive "$1" "$stage/entries" 2>/dev/null)" = ok ] || return 1
    COPYFILE_DISABLE=1 tar -xkf "$stage/archive.tar" --no-same-owner --no-same-permissions -C "$stage/files" 2>/dev/null || return 1
    mv "$stage/files" "$cache_dir" || return 1
    prune_clip_cache "$drop_id"
    printf '%s\n' "$drop_id"
)

pack_clip_upload() (
    list=$1
    archive=$2
    max_wire=$3
    item_count=0
    set --
    while IFS= read -r path || [ -n "$path" ]; do
        case "$path" in /*) ;; *) return 1 ;; esac
        if [ -L "$path" ] || { [ ! -f "$path" ] && [ ! -d "$path" ]; }; then return 1; fi
        base=${path##*/}
        parent=${path%/*}
        # Limit the preflight traversal before invoking tar. Do not follow links.
        count=$(find "$path" -xdev \( \( -type d -o -type f \) -print -o -exec printf 'invalid\n' \; -quit \) 2>/dev/null |
            awk -v remaining="$((2000 - item_count))" '
                $0 == "invalid" || NR > remaining { invalid = 1; exit }
                END { if (invalid || NR == 0) exit 1; print NR }
            ') || return 1
        item_count=$((item_count + count))
        set -- ${1+"$@"} -C "${parent:-/}" "./$base"
    done < "$list"
    [ "$#" -gt 0 ] || return 1
    ulimit -f "$((max_wire / 512))" || return 1
    # Use an uncompressed streaming archive and suppress resource-fork sidecars.
    COPYFILE_DISABLE=1 tar -cf "$archive" --one-file-system ${1+"$@"} 2>/dev/null
)

upload_clip_files() (
    umask 077
    selection=$1
    stage=$(mktemp -d "$TMP_DIR/clip_upload.XXXXXX") || { rm -f "$selection"; return 1; }
    trap 'rm -f "$selection"; rm -rf "$stage"' EXIT
    trap 'exit 1' INT TERM
    osascript -l JavaScript "$APP_DIR/drop-resolve.js" local-clip-paths "$selection" \
        "${DROP_MOUNT:-}" "${DROP_CACHE:-}" "${CLIP_CACHE:-}" "${SHARE_MOUNT:-}" \
        "${DRIVE_MOUNT_ROOT:-}" "${FOLDER_MOUNT_ROOT:-}" >"$stage/paths" 2>/dev/null || return 1
    [ -s "$stage/paths" ] && pack_clip_upload "$stage/paths" "$stage/upload.tar" "$(($2 + 4194304))" || return 1
    for attempt in first retry; do
        read_clip_file_config
        [ "$upload_files" = 1 ] && [ "$archive_bytes" = "$2" ] || return 1
        read_clipboard_change_count
        [ "$clip_cc" = "$3" ] && ! clipboard_poll_interrupted || return 1
        # Reuse the original base on retry. If the first response was lost
        # after committing, the host comparison will reject the duplicate.
        code=$(curl -sS -m 60 -X POST -o /dev/null -w '%{http_code}' \
            -H "Authorization: Bearer $REIMS_TOKEN" -H 'Content-Type: application/x-tar' \
            -H "X-Clip-Base-Seq: $4" --upload-file "$stage/upload.tar" \
            "$REIMS_HOST_URL/v1/clipboard" 2>/dev/null) || code=000
        case "$code" in
            200|204) return 0 ;;
            000|502|503|504) [ "$attempt" = first ] || return 1; sleep 1 ;;
            *) return 1 ;;
        esac
    done
)

local_clip_hash() {
    case "$1" in
        files) hash_files_file "$2" ;;
        png) hash_png_file "$2" ;;
        text) hash_file "$2" ;;
        empty) echo "empty" ;;
    esac
}

read_clipboard_for_sync() {
    read_ok=1
    read_cc=""
    read_kind=$(read_local_clipboard "$clip_in")
    read_hash=""
    if [ "$read_kind" = error ]; then
        read_ok=0
        return 0
    fi
    read_hash=$(local_clip_hash "$read_kind" "$clip_in")
    # Only associate the snapshot with a count if it stayed stable through the read.
    if [ -n "$1" ]; then
        read_clipboard_change_count
        if [ "$1" = "$clip_cc" ]; then
            read_cc="$1"
        fi
    fi
}

clip_header() {
    while IFS=':' read -r hdr_key hdr_val; do
        case "$1:$hdr_key" in
            x-clip-hash:[Xx]-[Cc][Ll][Ii][Pp]-[Hh][Aa][Ss][Hh]|\
            x-clip-kind:[Xx]-[Cc][Ll][Ii][Pp]-[Kk][Ii][Nn][Dd]|\
            x-clip-seq:[Xx]-[Cc][Ll][Ii][Pp]-[Ss][Ee][Qq]|\
            x-reims-clipboard-ack:[Xx]-[Rr][Ee][Ii][Mm][Ss]-[Cc][Ll][Ii][Pp][Bb][Oo][Aa][Rr][Dd]-[Aa][Cc][Kk]|\
            x-reims-clipboard-generation:[Xx]-[Rr][Ee][Ii][Mm][Ss]-[Cc][Ll][Ii][Pp][Bb][Oo][Aa][Rr][Dd]-[Gg][Ee][Nn][Ee][Rr][Aa][Tt][Ii][Oo][Nn]|\
            x-reims-clipboard-request:[Xx]-[Rr][Ee][Ii][Mm][Ss]-[Cc][Ll][Ii][Pp][Bb][Oo][Aa][Rr][Dd]-[Rr][Ee][Qq][Uu][Ee][Ss][Tt]|\
            x-reims-clipboard-recheck:[Xx]-[Rr][Ee][Ii][Mm][Ss]-[Cc][Ll][Ii][Pp][Bb][Oo][Aa][Rr][Dd]-[Rr][Ee][Cc][Hh][Ee][Cc][Kk]|\
            x-reims-clipboard-file-request:[Xx]-[Rr][Ee][Ii][Mm][Ss]-[Cc][Ll][Ii][Pp][Bb][Oo][Aa][Rr][Dd]-[Ff][Ii][Ll][Ee]-[Rr][Ee][Qq][Uu][Ee][Ss][Tt])
                hdr_val=${hdr_val#"${hdr_val%%[![:space:]]*}"}
                hdr_val=${hdr_val%"${hdr_val##*[![:space:]]}"}
                printf '%s\n' "$hdr_val"
                return 0
                ;;
        esac
    done < "$hdr_out"
}

acknowledge_clipboard() {
    [ "$(clip_header x-reims-clipboard-ack)" = 1 ] &&
        [ "$read_ok" = 1 ] && [ -n "$read_cc" ] && ! clipboard_poll_interrupted || return 0
    if [ "$1" != 1 ]; then
        # macOS can re-encode PNGs, and a file offer's hash identifies the
        # Windows manifest, so only text has the same wire and read-back hash.
        [ "$read_kind" = "$new_kind" ] || return 0
        [ "$new_kind" != text ] || [ "$read_hash" = "$new_hash" ] || return 0
    fi
    case "$new_seq" in ''|*[!0-9]*) return 0 ;; esac
    case "$new_hash" in ''|*[!0-9a-f]*) return 0 ;; esac
    ack_generation=$(clip_header x-reims-clipboard-generation)
    case "$ack_generation" in ''|0*|*[!0-9]*) return 0 ;; esac
    ack_request=$(clip_header x-reims-clipboard-request)
    case "$ack_request" in ''|*[!ABCDEFGHIJKLMNOPQRSTUVWXYZ234567]*) return 0 ;; esac
    [ "${#new_seq}" -le 10 ] && [ "${#new_hash}" -eq 64 ] &&
        [ "${#ack_generation}" -le 20 ] && [ "${#ack_request}" -eq 26 ] || return 0
    curl -fsS -m 1 -X POST -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "X-Clip-Seq: $new_seq" -H "X-Clip-Hash: $new_hash" \
        -H "X-Reims-Clipboard-Generation: $ack_generation" \
        -H "X-Reims-Clipboard-Request: $ack_request" \
        "$REIMS_HOST_URL/v1/clipboard/applied" >/dev/null 2>&1 || true
}

ack_file_clipboard() (
    receipt=$(clip_header x-reims-clipboard-file-request)
    case "$receipt" in ''|*[!ABCDEFGHIJKLMNOPQRSTUVWXYZ234567]*) return 0 ;; esac
    case "$1" in ''|*[!0-9]*) return 0 ;; esac
    case "$2" in ''|*[!0123456789abcdef]*) return 0 ;; esac
    [ "${#receipt}" -eq 26 ] && [ "${#1}" -le 10 ] && [ "${#2}" -eq 64 ] || return 0
    curl -fsS -m 2 -X POST -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "X-Reims-Clipboard-File-Request: $receipt" -H "X-Clip-Seq: $1" -H "X-Clip-Hash: $2" \
        "$REIMS_HOST_URL/v1/clipboard/files/applied" >/dev/null 2>&1 || true
)

last_local_hash=""
synced_local_cc=""
synced_local_kind=""
last_server_hash=""
last_server_seq=""
unreadable_baseline=0
readback_kind=""
readback_cc=""
file_retry_hash=""
file_retry_polls=0
file_upload_pid=""
file_upload_cc=""
tick=0
TAB=$(printf '\t')

clip_lock_recent() {
    lock_at="$2"
    case "$lock_at" in
        ""|*[!0-9]*)
            lock_at=$(stat -f %m "$1" 2>/dev/null) ||
                lock_at=$(stat -c %Y "$1" 2>/dev/null) || return 1
            ;;
    esac
    [ "$lock_at" -ge "$(($(date +%s) - 15))" ]
}

clip_lock_owner_active() {
    case "$2" in
        ""|0|*[!0-9]*) clip_lock_recent "$1" "$3" ;;
        *) kill -0 "$2" 2>/dev/null ;;
    esac
}

acquire_clip_lock() {
    if ! mkdir "$CLIP_LOCK" 2>/dev/null; then
        lock_pid=""
        lock_time=""
        [ ! -f "$CLIP_LOCK/pid" ] || IFS= read -r lock_pid < "$CLIP_LOCK/pid" || lock_pid=""
        [ ! -f "$CLIP_LOCK/at" ] || IFS= read -r lock_time < "$CLIP_LOCK/at" || lock_time=""
        clip_lock_owner_active "$CLIP_LOCK" "$lock_pid" "$lock_time" && return 1

        # Serialize stale lock removal and recheck ownership before deleting.
        (
            reap_lock="$CLIP_LOCK.reaping.$(sh -c 'echo $PPID')"
            mkdir "$reap_lock" 2>/dev/null || exit 1
            trap 'rmdir "$reap_lock"' EXIT
            trap 'exit 1' INT TERM
            for claim in "$CLIP_LOCK".reaping.*; do
                [ "$claim" != "$reap_lock" ] || continue
                kill -0 "${claim##*.}" 2>/dev/null && exit 1
                rmdir "$claim" 2>/dev/null || true
            done
            lock_pid=""
            lock_time=""
            [ ! -f "$CLIP_LOCK/pid" ] || IFS= read -r lock_pid < "$CLIP_LOCK/pid" || lock_pid=""
            [ ! -f "$CLIP_LOCK/at" ] || IFS= read -r lock_time < "$CLIP_LOCK/at" || lock_time=""
            [ -d "$CLIP_LOCK" ] || exit 0
            clip_lock_owner_active "$CLIP_LOCK" "$lock_pid" "$lock_time" && exit 1
            rm -rf "$CLIP_LOCK"
        ) || return 1
        mkdir "$CLIP_LOCK" 2>/dev/null || return 1
    fi
    printf '%s\n' "$cur_pid" > "$CLIP_LOCK/pid"
    date +%s > "$CLIP_LOCK/at"
}

release_clip_lock() {
    lock_pid=""
    [ ! -f "$CLIP_LOCK/pid" ] || IFS= read -r lock_pid < "$CLIP_LOCK/pid" || lock_pid=""
    [ -z "$lock_pid" ] || [ "$lock_pid" = "${cur_pid:-}" ] || return 0
    rm -f "$CLIP_LOCK/at" "$CLIP_LOCK/pid" 2>/dev/null || true
    rmdir "$CLIP_LOCK" 2>/dev/null || true
}

inject_lock_active() {
    if [ -n "${DROP_INJECT_LOCK:-}" ] && [ -f "$DROP_INJECT_LOCK" ]; then return 0; fi
    [ -f "$INJECT_LOCK" ] || return 1
    lock_value=""
    IFS= read -r lock_value < "$INJECT_LOCK" || lock_value=""
    case "$lock_value" in
        *:*) lock_pid="${lock_value%%:*}"; lock_time="${lock_value#*:}" ;;
        *) lock_pid=""; lock_time="$lock_value" ;;
    esac
    clip_lock_owner_active "$INJECT_LOCK" "$lock_pid" "$lock_time" && return 0
    rm -f "$INJECT_LOCK" 2>/dev/null || true
    return 1
}

clipboard_poll_interrupted() {
    [ -f "$INJECT_LOCK.completed" ] || inject_lock_active
}

remember_pre_get_clipboard() {
    if [ "$local_kind" != error ] && [ -z "$last_local_hash" ]; then
        last_local_hash="$cur_hash"
    fi
}

defer_file_delivery() {
    remember_pre_get_clipboard
    file_retry_hash="$new_hash"
    file_retry_polls=3
    last_server_seq="$new_seq"
}

sync_clipboard() {
    if [ -z "$REIMS_HOST_URL" ] || [ -z "$REIMS_TOKEN" ]; then
        sleep 2
        return 0
    fi
    if ! acquire_clip_lock; then
        sleep 1
        return 0
    fi
    if inject_lock_active; then
        release_clip_lock
        sleep 1
        return 0
    fi
    # Clear the previous injection marker while holding the clipboard lock.
    input_restored=0
    if [ -f "$INJECT_LOCK.completed" ]; then
        if ! rm -f "$INJECT_LOCK.completed"; then
            release_clip_lock
            sleep 1
            return 0
        fi
        input_restored=1
    fi
    clip_in="$TMP_DIR/clip_in"
    clip_out="$TMP_DIR/clip_out"
    hdr_out="$TMP_DIR/clip_hdr"

    read_clipboard_change_count
    cur_cc="$clip_cc"
    if [ -n "$cur_cc" ] && [ "$cur_cc" = "$synced_local_cc" ] && [ -n "$last_local_hash" ]; then
        read_cc="$cur_cc"
        local_kind="$synced_local_kind"
        cur_hash="$last_local_hash"
    else
        read_clipboard_for_sync "$cur_cc"
        local_kind="$read_kind"
        cur_hash="$read_hash"
    fi
    if clipboard_poll_interrupted; then
        release_clip_lock
        return 0
    fi
    # Recover the baseline after a successful text or PNG write whose
    # readback failed. A later copy has a different pasteboard change count.
    if [ "$local_kind" != error ] && [ -n "$readback_kind" ]; then
        if [ "$local_kind" = "$readback_kind" ]; then
            if [ -z "$read_cc" ]; then
                local_kind=error
            elif [ -z "$readback_cc" ] || [ "$read_cc" = "$readback_cc" ]; then
                last_local_hash="$cur_hash"
            fi
        fi
        if [ "$local_kind" != error ]; then readback_kind=""; fi
    fi
    if [ "$local_kind" != error ] && [ "$cur_cc" != "$synced_local_cc" ]; then
        synced_local_cc=""
    fi
    release_clip_lock
    post_conflict=0

    if [ "$local_kind" = files ]; then
        read_clip_file_config
        if [ "$upload_files" = 1 ] && [ "$archive_bytes" -gt 0 ] &&
            [ -n "$last_server_seq" ] && [ -n "$read_cc" ] &&
            [ -n "${APP_DIR:-}" ] && [ -f "$APP_DIR/drop-resolve.js" ] &&
            { [ "$cur_hash" != "$last_local_hash" ] ||
                { [ "$read_cc" != "$file_upload_cc" ] && [ "$input_restored" = 0 ]; }; } &&
            { [ -z "$file_upload_pid" ] || ! kill -0 "$file_upload_pid" 2>/dev/null; }; then
            # Freeze the URL list before returning to the polling loop.
            if clip_selection=$(mktemp "$TMP_DIR/clip_selection.XXXXXX") && cp "$clip_in" "$clip_selection"; then
                upload_clip_files "$clip_selection" "$archive_bytes" "$read_cc" "$last_server_seq" >/dev/null 2>&1 &
                file_upload_pid=$!
                file_upload_cc="$read_cc"
            elif [ -n "${clip_selection:-}" ]; then
                rm -f "$clip_selection"
            fi
        elif [ "$input_restored" = 1 ] && [ "$cur_hash" = "$last_local_hash" ]; then
            file_upload_cc="$read_cc"
        fi
        last_local_hash="$cur_hash"
        synced_local_cc="$read_cc"
        synced_local_kind="$local_kind"
    elif { [ "$local_kind" = text ] || [ "$local_kind" = png ]; } &&
         { [ -n "$last_local_hash" ] || [ "$unreadable_baseline" = 1 ]; } &&
         [ "$cur_hash" != "$last_local_hash" ]; then
        ct="text/plain; charset=utf-8"
        [ "$local_kind" = "png" ] && ct="image/png"
        set --
        if [ -n "$last_server_seq" ]; then
            set -- -H "X-Clip-Base-Seq: $last_server_seq"
        fi
        code=$(curl -sS -m 5 -X POST -D "$hdr_out" -o /dev/null -w '%{http_code}' \
            -H "Authorization: Bearer $REIMS_TOKEN" \
            -H "Content-Type: $ct" ${1+"$@"} \
            --data-binary "@$clip_in" \
            "$REIMS_HOST_URL/v1/clipboard" 2>/dev/null) || code=000
        case "$code" in
            200)
                last_local_hash="$cur_hash"
                synced_local_cc="$read_cc"
                synced_local_kind="$local_kind"
                last_server_hash=$(clip_header x-clip-hash)
                last_server_seq=$(clip_header x-clip-seq)
                file_retry_polls=0
                return 0
                ;;
            204|413)
                last_local_hash="$cur_hash"
                synced_local_cc="$read_cc"
                synced_local_kind="$local_kind"
                if [ -z "$last_server_seq" ]; then
                    last_server_hash=""
                fi
                ;;
            409)
                post_conflict=1
                ;;
        esac
    fi

    # Long-poll up to 2s: host changes return immediately (~150ms), idle stays quiet.
    poll_hash="$last_server_hash"
    cooling_file=0
    if [ "$file_retry_polls" -gt 0 ]; then
        # Poll for a new event during cooldown without acknowledging delivery.
        cooling_file=1
        poll_hash="$file_retry_hash"
        file_retry_polls=$((file_retry_polls - 1))
    fi
    clip_url="$REIMS_HOST_URL/v1/clipboard?since=$poll_hash&wait=2&accept=image,files"
    if [ -n "$last_server_seq" ]; then
        clip_url="$clip_url&since_seq=$last_server_seq"
    fi
    code=$(curl -sS -m 5 -D "$hdr_out" -o "$clip_out" -w '%{http_code}' \
        -H "Authorization: Bearer $REIMS_TOKEN" -H "Accept: image/png" \
        -H "X-Reims-Clipboard-Ack: 1" -H "X-Reims-Clipboard-File-Receipt: 1" \
        "$clip_url" 2>/dev/null) || code=000
    case "$code" in
        200)
            new_hash=$(clip_header x-clip-hash)
            [ -n "$new_hash" ] || { sleep 2; return 0; }
            new_kind=$(clip_header x-clip-kind)
            new_seq=$(clip_header x-clip-seq)
            file_applied=0
            if [ "$cooling_file" = 1 ] && [ "$new_hash" = "$poll_hash" ]; then
                # A host that ignores conditional polls can return immediately.
                last_server_seq="$new_seq"
                sleep 2
                return 0
            fi
            file_retry_polls=0
            acquire_clip_lock || {
                remember_pre_get_clipboard
                return 0
            }
            if clipboard_poll_interrupted; then
                remember_pre_get_clipboard
                release_clip_lock
                return 0
            fi
            read_clipboard_change_count
            if [ "$local_kind" != error ] && [ -n "$read_cc" ] && [ "$clip_cc" = "$read_cc" ]; then
                read_ok=1
                read_kind="$local_kind"
                read_hash="$cur_hash"
            else
                read_clipboard_for_sync "$clip_cc"
            fi
            post_get_hash="$read_hash"
            if clipboard_poll_interrupted; then
                release_clip_lock
                return 0
            fi
            if [ "$read_ok" = 0 ] ||
                { [ "$local_kind" != error ] && [ "$post_get_hash" != "$cur_hash" ]; } ||
                { [ "$local_kind" = error ] && [ -n "$cur_cc" ] && [ "$cur_cc" != "$read_cc" ]; }; then
                remember_pre_get_clipboard
                if [ "$read_ok" = 1 ]; then synced_local_cc=""; fi
                last_server_seq="$new_seq"
                if [ "$read_ok" = 0 ] && [ "$new_kind" = files ]; then defer_file_delivery; fi
                release_clip_lock
                return 0
            fi
            if [ "$(clip_header x-reims-clipboard-recheck)" = 1 ]; then
                # A paste of an unchanged host snapshot uses the current
                # ordinary macOS clipboard. A newer guest copy keeps ownership.
                release_clip_lock
                acknowledge_clipboard 1
                return 0
            fi
            if [ "$new_hash" != "$post_get_hash" ]; then
                if [ "$new_kind" = files ]; then
                    delivery=0
                    write_local_files "$clip_out" "$read_cc" || delivery=$?
                    if [ "$delivery" = 3 ]; then
                        # The permission dialog can wait for the user while IME keeps running.
                        release_clip_lock
                        drop_access=$(probe_drop_mount) || drop_access=unhealthy
                        if ! acquire_clip_lock; then
                            defer_file_delivery
                            return 0
                        fi
                        if clipboard_poll_interrupted; then
                            defer_file_delivery
                            release_clip_lock
                            return 0
                        fi
                        delivery=2
                        if [ "$drop_access" = ok ] && [ -n "$read_cc" ]; then
                            delivery=0
                            write_local_files "$clip_out" "$read_cc" || delivery=$?
                            [ "$delivery" != 3 ] || delivery=2
                        fi
                    fi
                    if [ "$delivery" = 2 ] && [ -n "$read_cc" ]; then
                        read_clip_file_config
                        if [ "$archive_bytes" -gt 0 ]; then
                            # Keep IME responsive during HTTP I/O. Require the original
                            # change count again before changing the pasteboard.
                            release_clip_lock
                            cache_id=$(stage_clip_archive "$clip_out" "$archive_bytes") || cache_id=""
                            if ! acquire_clip_lock; then
                                defer_file_delivery
                                return 0
                            fi
                            read_clip_file_config
                            if [ -n "$cache_id" ] && [ "$archive_bytes" -gt 0 ] && ! clipboard_poll_interrupted &&
                                [ "$(osascript -l JavaScript "$APP_DIR/drop-resolve.js" write-clip-files \
                                    "$clip_out" "$CLIP_CACHE" "$read_cc" cache 2>/dev/null)" = ok ]; then
                                delivery=0
                            fi
                        fi
                    fi
                    if [ "$delivery" != 0 ]; then
                        defer_file_delivery
                        release_clip_lock
                        return 0
                    fi
                elif [ "$new_kind" = "png" ]; then
                    write_local_png "$clip_out" || { release_clip_lock; sleep 2; return 0; }
                else
                    pbcopy <"$clip_out" 2>/dev/null || { release_clip_lock; sleep 2; return 0; }
                fi
                read_clipboard_change_count
                write_cc="$clip_cc"
                read_clipboard_for_sync "$write_cc"
                if clipboard_poll_interrupted; then
                    release_clip_lock
                    return 0
                fi
                if [ "$new_kind" = files ] &&
                    { [ "$read_kind" != files ] || { [ -n "$write_cc" ] && [ "$read_cc" != "$write_cc" ]; }; }; then
                    defer_file_delivery
                    release_clip_lock
                    return 0
                fi
                if [ "$new_kind" = files ] && [ -n "$write_cc" ] && [ "$read_cc" = "$write_cc" ]; then
                    file_applied=1
                fi
                post_get_hash="$read_hash"
            fi
            release_clip_lock
            if [ "$read_ok" = 1 ]; then
                last_local_hash="$post_get_hash"
                synced_local_cc="$read_cc"
                synced_local_kind="$read_kind"
                readback_kind=""
            else
                readback_kind="${new_kind:-text}"
                readback_cc="$write_cc"
            fi
            last_server_hash="$new_hash"
            last_server_seq="$new_seq"
            acknowledge_clipboard 0
            if [ "$file_applied" = 1 ] && ! clipboard_poll_interrupted; then
                ack_file_clipboard "$new_seq" "$new_hash"
            fi
            ;;
        204|304)
            if [ -z "$last_local_hash" ]; then
                if [ "$local_kind" = error ]; then
                    unreadable_baseline=1
                else
                    last_local_hash="$cur_hash"
                fi
            fi
            if [ "$code" = 204 ]; then
                last_server_seq=$(clip_header x-clip-seq)
            else
                new_seq=$(clip_header x-clip-seq)
                if [ -n "$new_seq" ]; then
                    last_server_seq="$new_seq"
                fi
                new_hash=$(clip_header x-clip-hash)
                if [ "$post_conflict" = 1 ] && [ -z "$new_hash" ]; then
                    last_local_hash="$cur_hash"
                fi
            fi
            if [ "$local_kind" != error ] && [ "$last_local_hash" = "$cur_hash" ]; then
                synced_local_cc="$read_cc"
                synced_local_kind="$local_kind"
            fi
            ;;
        503)
            # Feature disabled on host: back off instead of busy-looping osascript + curl.
            sleep 5
            ;;
        *)
            sleep 2
            ;;
    esac
}

clipboard_loop() {
    cur_pid=$(sh -c 'echo $PPID')
    trap 'jobs -p | while IFS= read -r job; do kill "$job" 2>/dev/null || true; done' EXIT
    trap 'exit 0' INT TERM
    while :; do
        load_conf
        clip_enabled=1
        if [ -f "$TMP_DIR/clip_enabled" ]; then
            read -r clip_enabled < "$TMP_DIR/clip_enabled"
        fi
        if [ "$clip_enabled" = "1" ]; then
            sync_clipboard
        else
            sleep 3
            if [ -n "$REIMS_HOST_URL" ] && [ -n "$REIMS_TOKEN" ]; then
                cfg_json=$(curl -fsS -m 3 -H "Authorization: Bearer $REIMS_TOKEN" "$REIMS_HOST_URL/v1/config" 2>/dev/null) || continue
                if [ -n "$cfg_json" ] && ! printf '%s' "$cfg_json" | grep -q '"clipboard_enabled"[[:space:]]*:[[:space:]]*false'; then
                    printf '1\n' > "$TMP_DIR/clip_enabled.worker.tmp" &&
                        mv -f "$TMP_DIR/clip_enabled.worker.tmp" "$TMP_DIR/clip_enabled"
                fi
            fi
        fi
    done
}

` + strings.ReplaceAll(guestFileSync+guestDropAgent, "\r\n", "\n") + `

inject_text() {
    if [ -n "${APP_DIR:-}" ] && [ -f "$APP_DIR/drop-resolve.js" ]; then
        REIMS_TOKEN="$REIMS_TOKEN" osascript -l JavaScript "$APP_DIR/drop-resolve.js" inject-text \
            "$1" "$REIMS_HOST_URL/v1/text-input/ack" "$2" >/dev/null
        return $?
    fi

    bak="$TMP_DIR/txt_clip_bak"
    cur_chk="$TMP_DIR/txt_clip_chk"
    bak_kind=$(read_local_clipboard "$bak" keep_tiff)
    [ "$bak_kind" != error ] || return 1
    pbcopy <"$1" 2>/dev/null || return 1
    inj_hash=$(hash_file "$1")
    curl -fsS -m 8 -X POST -H "Authorization: Bearer $REIMS_TOKEN" \
        "$REIMS_HOST_URL/v1/text-input/ack?id=$2" >/dev/null 2>&1 || true
    cur_kind=$(read_local_clipboard "$cur_chk" keep_tiff)
    if [ "$cur_kind" = text ] && [ "$(local_clip_hash "$cur_kind" "$cur_chk")" = "$inj_hash" ]; then
        case "$bak_kind" in
            text) [ ! -s "$bak" ] || pbcopy <"$bak" 2>/dev/null || true ;;
            png) [ ! -s "$bak" ] || write_local_png "$bak" || true ;;
            tiff) osascript -e "set the clipboard to (read (POSIX file \"$bak\") as TIFF picture)" >/dev/null 2>&1 || true ;;
            empty) pbcopy </dev/null 2>/dev/null || true ;;
        esac
    fi
}

text_input_loop() {
    trap 'exit 0' INT TERM
    cur_pid=$(sh -c 'echo $PPID')
    hdr="$TMP_DIR/txt_hdr"
    body="$TMP_DIR/txt_body"
    while :; do
        load_conf
        if [ -z "$REIMS_HOST_URL" ] || [ -z "$REIMS_TOKEN" ]; then
            sleep 2
            continue
        fi
        code=$(curl -sS -m 30 -D "$hdr" -o "$body" -w '%{http_code}' \
            -H "Authorization: Bearer $REIMS_TOKEN" \
            "$REIMS_HOST_URL/v1/text-input?wait=25" 2>/dev/null || echo "000")
        if [ "$code" = "200" ]; then
            input_id=$(awk 'tolower($1)=="x-input-id:" {gsub(/\r/,"",$2); print $2; exit}' "$hdr")
            [ -n "$input_id" ] || continue
            attempts=0
            while ! acquire_clip_lock; do
                attempts=$((attempts + 1))
                [ "$attempts" -lt 35 ] || break
                sleep 0.1
            done
            [ "$attempts" -lt 35 ] || continue
            trap 'rm -f "$INJECT_LOCK" 2>/dev/null || true; release_clip_lock' EXIT
            printf '%s:%s\n' "$cur_pid" "$(date +%s)" > "$INJECT_LOCK"
            inject_text "$body" "$input_id" || echo "Text injection failed" >&2
            # A poll that released the lock for its GET still holds an older snapshot.
            mv -f "$INJECT_LOCK" "$INJECT_LOCK.completed" || rm -f "$INJECT_LOCK"
            trap - EXIT
            release_clip_lock
        elif [ "$code" != "204" ]; then
            sleep 1
        fi
    done
}

reap_file_sync() {
    [ -n "${FILE_SYNC_PID:-}" ] || return 0
    # A completed child can still answer kill -0 until it is reaped.
    if [ ! -f "$FILE_SYNC_DONE" ] && kill -0 "$FILE_SYNC_PID" 2>/dev/null; then
        case "$(ps -o stat= -p "$FILE_SYNC_PID" 2>/dev/null || true)" in
            *Z*) ;;
            *) return 0 ;;
        esac
    fi
    wait "$FILE_SYNC_PID" 2>/dev/null || true
    FILE_SYNC_PID=""
    rm -f "$FILE_SYNC_DONE" 2>/dev/null || true
}

run_file_sync_async() {
    [ -z "$FILE_SYNC_PID" ] || return 0
    rm -f "$FILE_SYNC_DONE" || return
    (
        trap 'rm -f "$TMP_DIR/sync-download.part" 2>/dev/null || true; : > "$FILE_SYNC_DONE"' EXIT
        trap - INT TERM
        sync_files
    ) &
    FILE_SYNC_PID=$!
}

text_input_loop &
TEXT_INPUT_PID=$!
drop_events_loop &
DROP_EVENTS_PID=$!
clipboard_loop &
CLIPBOARD_PID=$!

while :; do
    reap_file_sync
    if [ $((tick % 5)) -eq 0 ]; then
        load_conf
        apply_host_config
        ensure_webdav_mount
        ensure_drop_webdav_mount
        report_status; if command -v maybe_report_env_audit >/dev/null 2>&1; then maybe_report_env_audit; fi
    else
        drop_mount_denied=false
        [ ! -f "$TMP_DIR/drop_mount_denied" ] || drop_mount_denied=true
        if [ "$drop_mount_denied" != "${reported_drop_mount_denied:-false}" ]; then
            report_status
        fi
    fi
    if [ "$mount_mode" != "webdav" ] && [ $((tick % 2)) -eq 0 ]; then
        run_file_sync_async
    fi
    tick=$((tick + 1))
    sleep 2
done
`)
}

// GuestInstallScript returns the double-clickable / one-command installer script
// placed on /Volumes/REIMSTOOLS.
func GuestInstallScript() []byte {
	return []byte(`#!/bin/sh
set -e

SRC="/Volumes/REIMSTOOLS"
APP_DIR="$HOME/Library/Application Support/ReimsGuestTools"
PLIST="$HOME/Library/LaunchAgents/com.reimsgo.guest-tools.plist"
SHARE_SYNC="$HOME/ReimsShare"
SHARE_MOUNT="$HOME/ReimsShareMount"
DRIVE_MOUNT_ROOT="$HOME/ReimsWindowsDrives"
FOLDER_MOUNT_ROOT="$HOME/ReimsSharedFolders"
FOLDER_MODE_DIR="$APP_DIR/folder_modes"
FOLDER_DESKTOP_LINK="$HOME/Desktop/ReimsSharedFolders"
DESKTOP_LINK="$HOME/Desktop/ReimsShare"
` + guestIdentityHelpers + guestURLencode + folderMountHelpers + shareUnmountScript + `

if [ ! -f "$SRC/config" ] || [ ! -f "$SRC/guest-tools.sh" ]; then
    echo "REIMSTOOLS volume not found at $SRC" >&2
    exit 1
fi

uid=$(id -u)
if [ -f "$APP_DIR/config" ] && ! same_guest_identity "$APP_DIR/config" "$SRC/config"; then
    . "$APP_DIR/config"
    launchctl bootout "gui/$uid" "$PLIST" 2>/dev/null || launchctl unload "$PLIST" 2>/dev/null || true
    if ! unmount_reims_shares; then
        echo "Reims Guest Tools shares are busy. Close Finder windows or apps using the shares and retry installing." >&2
        exit 1
    fi
    if owns_folder_link; then
        rm -f "$FOLDER_DESKTOP_LINK"
    fi
    if [ -L "$DESKTOP_LINK" ] && [ "$(readlink "$DESKTOP_LINK")" = "$SHARE_MOUNT" ]; then
        rm -f "$DESKTOP_LINK"
    fi
    rm -f "$FOLDER_MODE_DIR"/* "$FOLDER_MODE_DIR/.mount_root"
fi

mkdir -p "$APP_DIR" "$HOME/Library/LaunchAgents" "$SHARE_SYNC" "$SHARE_MOUNT"
cp "$SRC/config" "$APP_DIR/config"
cp "$SRC/guest-tools.sh" "$APP_DIR/guest-tools.sh"
if [ -f "$SRC/drop-resolve.js" ]; then
    cp "$SRC/drop-resolve.js" "$APP_DIR/drop-resolve.js"
    chmod 755 "$APP_DIR/drop-resolve.js"
fi
if [ -f "$SRC/active-window-reporter.js" ]; then
    cp "$SRC/active-window-reporter.js" "$APP_DIR/active-window-reporter.js"
fi
chmod 600 "$APP_DIR/config"
chmod 755 "$APP_DIR/guest-tools.sh"
[ -e "$HOME/Desktop/ReimsShare" ] || ln -s "$SHARE_SYNC" "$HOME/Desktop/ReimsShare" 2>/dev/null || true

cf_enc="0x$(printf '%X' "$uid"):0x08000100:0x08000100"

cat >"$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.reimsgo.guest-tools</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>LANG</key>
    <string>en_US.UTF-8</string>
    <key>LC_ALL</key>
    <string>en_US.UTF-8</string>
    <key>__CF_USER_TEXT_ENCODING</key>
    <string>$cf_enc</string>
  </dict>
  <key>ProgramArguments</key>
  <array>
    <string>/bin/sh</string>
    <string>$APP_DIR/guest-tools.sh</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>$APP_DIR/agent.log</string>
  <key>StandardErrorPath</key>
  <string>$APP_DIR/agent.log</string>
</dict>
</plist>
EOF

launchctl bootout "gui/$uid" "$PLIST" 2>/dev/null || launchctl unload "$PLIST" 2>/dev/null || true
launchctl bootstrap "gui/$uid" "$PLIST" 2>/dev/null || launchctl load -w "$PLIST"

# Verify host bridge connectivity immediately.
. "$APP_DIR/config"
if curl -fsS -m 5 -H "Authorization: Bearer $REIMS_TOKEN" "$REIMS_HOST_URL/v1/ping" >/dev/null 2>&1; then
    echo "Reims Guest Tools installed and connected!"
    echo "Clipboard: UTF-8 text + PNG screenshots (two-way)"
    echo "Shared folder: ~/Desktop/ReimsShare (WebDAV live mount, auto-fallback to sync)"
    echo "Prevent-sleep: controlled live from Reims-Go host UI"
else
    echo "Reims Guest Tools installed (waiting for Windows host bridge at $REIMS_HOST_URL)..."
fi
` + guestTimezoneSelection + `
if [ -t 0 ]; then
    if tz=$(requested_timezone) && [ -n "$tz" ]; then
        printf 'Apply timezone %s and enable future sync with sudo? [y/N] ' "$tz"
        if read -r answer; then
            case "$answer" in
                y|Y|yes|YES)
                    if ! /bin/sh "$SRC/Apply-Timezone.command" "$tz"; then
                        echo "Timezone setup failed. You can retry with $SRC/Apply-Timezone.command." >&2
                    fi
                    ;;
            esac
        fi
    fi
fi
`)
}

// GuestUninstallScript removes Guest Tools and restores DNS while preserving user files.
func GuestUninstallScript() []byte {
	return []byte(`#!/bin/sh
set -e
case "$#:$*" in
    0:|1:--user-only) ;;
    *) echo "Usage: Uninstall-Reims-Tools.command [--user-only]" >&2; exit 1 ;;
esac
APP_DIR="$HOME/Library/Application Support/ReimsGuestTools"
CONF="$APP_DIR/config"
PLIST="$HOME/Library/LaunchAgents/com.reimsgo.guest-tools.plist"
SHARE_MOUNT="$HOME/ReimsShareMount"
DROP_MOUNT="$HOME/Library/Caches/ReimsDropMount"
DROP_CACHE="$HOME/Library/Caches/ReimsDropCache"
DRIVE_MOUNT_ROOT="$HOME/ReimsWindowsDrives"
FOLDER_MOUNT_ROOT="$HOME/ReimsSharedFolders"
FOLDER_MODE_DIR="$APP_DIR/folder_modes"
FOLDER_DESKTOP_LINK="$HOME/Desktop/ReimsSharedFolders"
DNS_PLIST=/Library/LaunchDaemons/com.reimsgo.dns-proxy.plist
DNS_DIR=/private/etc/reims-host-dns
if [ -f "$DNS_PLIST" ] || [ -f "$DNS_DIR/dns-proxy.previous-dns" ]; then
    DNS_DISABLE="$DNS_DIR/Disable-Host-DNS.command"
    if [ ! -x "$DNS_DISABLE" ]; then
        DNS_DISABLE=/Volumes/REIMSTOOLS/Disable-Host-DNS.command
    fi
    if [ ! -x "$DNS_DISABLE" ] || ! "$DNS_DISABLE"; then
        echo "Could not disable Host DNS. If needed, attach REIMSTOOLS, then retry uninstalling and approve the administrator prompt." >&2
        exit 1
    fi
fi
[ ! -f "$CONF" ] || . "$CONF"
` + guestURLencode + folderMountHelpers + shareUnmountScript + `
uid=$(id -u)
launchctl bootout "gui/$uid" "$PLIST" 2>/dev/null || launchctl unload "$PLIST" 2>/dev/null || true
if ! unmount_reims_shares; then
    echo "Reims Guest Tools shares are busy. Close files using the shares and retry uninstalling." >&2
    exit 1
fi
if owns_folder_link; then
    rm -f "$FOLDER_DESKTOP_LINK"
fi
rm -f "$PLIST"
rm -rf "$APP_DIR"
rm -rf "$DROP_CACHE"
rmdir "$DROP_MOUNT" 2>/dev/null || true
` + guestTimezoneUninstall + `
echo "Reims Guest Tools uninstalled. Your ~/ReimsShare files were kept."
`)
}

const guestIdentityHelpers = `
same_guest_identity() (
    unset REIMS_VM REIMS_TOKEN
    . "$1"
    old_vm=${REIMS_VM:-}
    old_token=${REIMS_TOKEN:-}
    unset REIMS_VM REIMS_TOKEN
    . "$2"
    [ "$old_vm" = "${REIMS_VM:-}" ] && [ "$old_token" = "${REIMS_TOKEN:-}" ]
)
`

const shareUnmountScript = `
unmount_reims_shares() (
    unmount_failed=0
    vm_route="/dav/$(urlencode "${REIMS_VM:-}")"
    if is_reims_dav_mounted "$SHARE_MOUNT" "$vm_route/"; then
        unmount_shared_folder "$SHARE_MOUNT" || unmount_failed=1
    fi
    if [ -n "${DROP_MOUNT:-}" ] && is_reims_dav_mounted "$DROP_MOUNT" "/dav-drop/$(urlencode "${REIMS_VM:-}")/"; then
        unmount_shared_folder "$DROP_MOUNT" || unmount_failed=1
    fi
    for mount_point in "$DRIVE_MOUNT_ROOT"/*; do
        [ -d "$mount_point" ] && [ ! -L "$mount_point" ] || continue
        letter=${mount_point##*/}
        if is_reims_dav_mounted "$mount_point" "$vm_route/drives/$letter/"; then
            if ! unmount_shared_folder "$mount_point"; then
                unmount_failed=1
                continue
            fi
        fi
        link="$HOME/Desktop/Windows $letter"
        if [ -L "$link" ] && [ "$(readlink "$link")" = "$mount_point" ]; then
            rm -f "$link"
        fi
        if ! is_drive_mounted "$mount_point"; then
            rmdir "$mount_point" 2>/dev/null || true
        fi
    done
    if [ ! -L "$FOLDER_MOUNT_ROOT" ]; then
        for folder_point in "$FOLDER_MOUNT_ROOT"/*; do
            [ -d "$folder_point" ] && [ ! -L "$folder_point" ] || continue
            owns_folder_mount_point "$folder_point" || continue
            unmount_folder_point "$folder_point" || unmount_failed=1
        done
        if [ -f "$FOLDER_MODE_DIR/.mount_root" ]; then
            rmdir "$FOLDER_MOUNT_ROOT" 2>/dev/null || true
        fi
    fi
    [ "$unmount_failed" = 0 ]
)
`

const guestURLencode = `
urlencode() {
    LC_ALL=C awk 'BEGIN {
        for (i = 0; i < 256; i++) ord[sprintf("%c", i)] = i
        s = ARGV[1]
        out = ""
        for (i = 1; i <= length(s); i++) {
            c = substr(s, i, 1)
            if (c ~ /[A-Za-z0-9._~\/-]/) out = out c
            else out = out sprintf("%%%02X", ord[c])
        }
        printf "%s", out
    }' "$1"
}
`

const folderMountHelpers = `
is_drive_mounted() {
    mount 2>/dev/null | grep -F "on $1 (" >/dev/null 2>&1
}

drive_mount_type() {
    [ ! -L "$1" ] || return 0
    mount 2>/dev/null | REIMS_MOUNT_TARGET=" on $1 (" awk '
        BEGIN { target = ENVIRON["REIMS_MOUNT_TARGET"] }
        pos = index($0, target) {
            split(substr($0, pos + length(target)), options, /[,)]/)
            print options[1]
            exit
        }
    '
}

unmount_unused_drives() {
    for drive_path in "$DRIVE_MOUNT_ROOT"/*; do
        [ -d "$drive_path" ] && [ ! -L "$drive_path" ] || continue
        drive_letter=${drive_path##*/}
        case "$drive_letter" in [A-Z]) ;; *) continue ;; esac
        case " $1 " in *" $drive_letter "*) continue ;; esac
        case "$(drive_mount_type "$drive_path")" in
            webdav)
                is_reims_dav_mounted "$drive_path" "/dav/$(urlencode "$REIMS_VM")/drives/$drive_letter/" || continue
                unmount_shared_folder "$drive_path" || continue
                ;;
            "") ;;
            *) continue ;;
        esac
        drive_link="$HOME/Desktop/Windows $drive_letter"
        if [ -L "$drive_link" ] && [ "$(readlink "$drive_link")" = "$drive_path" ]; then
            rm -f "$drive_link" 2>/dev/null || true
        fi
        rmdir "$drive_path" 2>/dev/null || true
    done
}

reims_dav_mount_match() {
    [ -n "${REIMS_VM:-}" ] && [ -n "${REIMS_HOST_URL:-}" ] || return 0
    mount_host=${REIMS_HOST_URL#http://}
    mount_host=${mount_host#https://}
    mount_host_clean=${mount_host%/}
    mount_host_name=${mount_host%%/*}
    mount_host_name=${mount_host_name%:*}
    mount 2>/dev/null | awk -v target=" on $1 (" -v expected="${mount_host_clean}${2%/}" -v expected_host="$mount_host_name" -v expected_route="${2%/}" '
        match($0, /^https?:\/\//) && (pos = index($0, target)) {
            split(substr($0, pos + length(target)), options, /[,)]/)
            if (options[1] != "webdav") next
            source = substr($0, RLENGTH + 1, pos - RLENGTH - 1)
            slash = index(source, "/")
            if (!slash) next
            host = substr(source, 1, slash - 1)
            sub(/^.*@/, "", host)
            route = substr(source, slash)
            sub(/\/$/, "", route)
            if (host route == expected) {
                matched = "exact"
                exit
            }
            host_name = host
            sub(/:[0-9]+$/, "", host_name)
            if (host_name == expected_host && route == expected_route) {
                matched = "stale"
            }
        }
        END { if (matched != "") print matched }
    '
}

is_reims_dav_mounted() {
    [ "$(reims_dav_mount_match "$1" "$2")" = "exact" ]
}

owns_folder_mount_point() {
    if is_drive_mounted "$1"; then
        is_reims_dav_mounted "$1" "/dav-folders/$(urlencode "${REIMS_VM:-}")/${1##*/}/"
    else
        [ -f "$FOLDER_MODE_DIR/${1##*/}" ]
    fi
}

unmount_shared_folder() {
    if is_drive_mounted "$1"; then
        umount "$1" >/dev/null 2>&1 || true
    fi
    ! is_drive_mounted "$1"
}

unmount_folder_point() {
    unmount_shared_folder "$1" || return 1
    case "$(cat "$FOLDER_MODE_DIR/${1##*/}" 2>/dev/null || true)" in
        *'|keep') ;;
        *) rmdir "$1" 2>/dev/null || true ;;
    esac
}

has_folder_mounts() {
    for mounted_folder in "$FOLDER_MOUNT_ROOT"/*; do
        [ -d "$mounted_folder" ] && [ ! -L "$mounted_folder" ] || continue
        is_reims_dav_mounted "$mounted_folder" "/dav-folders/$(urlencode "${REIMS_VM:-}")/${mounted_folder##*/}/" && return 0
    done
    return 1
}

owns_folder_link() {
    [ -L "$FOLDER_DESKTOP_LINK" ] && [ "$(readlink "$FOLDER_DESKTOP_LINK")" = "$FOLDER_MOUNT_ROOT" ]
}
`

// GuestPmsetScript offers an optional system-wide pmset configuration command
// for users who want persistent no-sleep settings even before login.
func GuestPmsetScript() []byte {
	return []byte(`#!/bin/sh
set -e
echo "Applying recommended macOS VM power settings (disables idle/display/disk sleep and Power Nap)..."
sudo pmset -a sleep 0 displaysleep 0 disksleep 0 powernap 0
echo "Done! Current pmset settings:"
pmset -g custom
`)
}
