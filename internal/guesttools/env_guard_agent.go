package guesttools

import "strconv"

var guestEnvGuardAgent = `
env_audit_last_at=0
env_audit_last_seq=0
env_audit_requested_seq=0
env_audit_interval=300
clock_sync_last_at=0
env_locale_applied=""
env_locale_error=""

check_cow_guest_identity() {
    [ -n "${HOME:-}" ] || return 0
    id_dir=${APP_DIR:-$HOME/Library/Application Support/ReimsGuestTools}
    cfg_file="$id_dir/config"
    uuid_file="$id_dir/.reims-hw-uuid"
    mounted_cfg="/Volumes/REIMSTOOLS/config"
    hw_uuid=$(/usr/sbin/ioreg -rd1 -c IOPlatformExpertDevice 2>/dev/null | /usr/bin/awk -F'"' '/IOPlatformUUID/{print $4; exit}' || true)
    [ -n "$hw_uuid" ] || return 0

    if [ -r "$mounted_cfg" ]; then
        mounted_expected=$(unset REIMS_EXPECTED_UUID; . "$mounted_cfg" >/dev/null 2>&1 || true; printf '%s' "${REIMS_EXPECTED_UUID:-}")
        if [ -f "$cfg_file" ]; then
            rebind=0
            if command -v same_guest_identity >/dev/null 2>&1 && ! same_guest_identity "$cfg_file" "$mounted_cfg"; then
                rebind=1
            fi
            if [ -n "$mounted_expected" ] && [ "$mounted_expected" = "$hw_uuid" ]; then
                cached_uuid=$(/bin/cat "$uuid_file" 2>/dev/null || true)
                [ "$cached_uuid" = "$hw_uuid" ] || rebind=1
            fi
            if [ "$rebind" -eq 1 ]; then
                /bin/mkdir -p "$id_dir"
                /bin/cp -f "$mounted_cfg" "$cfg_file" 2>/dev/null || true
                /bin/chmod 600 "$cfg_file" 2>/dev/null || true
                . "$cfg_file" 2>/dev/null || true
            fi
        fi
        /bin/mkdir -p "$id_dir" 2>/dev/null || true
        printf '%s\n' "$hw_uuid" >"$uuid_file" 2>/dev/null || true
        return 0
    fi

    if [ -f "$uuid_file" ]; then
        cached_uuid=$(/bin/cat "$uuid_file" 2>/dev/null || true)
        if [ -n "$cached_uuid" ] && [ "$cached_uuid" != "$hw_uuid" ]; then
            /bin/rm -f "$cfg_file" 2>/dev/null || true
            REIMS_TOKEN=""
            REIMS_VM=""
        fi
    else
        /bin/mkdir -p "$id_dir" 2>/dev/null || true
        printf '%s\n' "$hw_uuid" >"$uuid_file" 2>/dev/null || true
    fi
}

config_json_str() {
    key="$2"
    case "$1" in
        *"\"$key\":\""*)
            val=${1#*"\"$key\":\""}
            printf '%s\n' "${val%%\"*}"
            ;;
        *) return 1 ;;
    esac
}

config_json_num() {
    key="$2"
    case "$1" in
        *"\"$key\":"*)
            val=${1#*"\"$key\":"}
            val=${val%%,*}
            val=${val%%\}*}
            case "$val" in
                ""|*[!0-9]*) return 1 ;;
                *) printf '%s\n' "$val" ;;
            esac
            ;;
        *) return 1 ;;
    esac
}

config_json_bool() {
    key="$2"
    case "$1" in
        *"\"$key\":true"*) printf 'true\n' ;;
        *"\"$key\":false"*) printf 'false\n' ;;
        *) return 1 ;;
    esac
}

valid_apple_locale() {
    case "$1" in
        ""|*[!a-zA-Z0-9_@=.-]*) return 1 ;;
    esac
    base=${1%%@*}
    case "$base" in
        [a-z][a-z]_[A-Z][A-Z]|[a-z][a-z]) return 0 ;;
        *) return 1 ;;
    esac
}

current_apple_locale() {
    val=$(/usr/bin/defaults read -g AppleLocale 2>/dev/null || true)
    val=$(printf '%s' "$val" | tr -d '[:space:]')
    if valid_apple_locale "$val"; then
        printf '%s\n' "$val"
    fi
}

current_apple_languages_json() {
    raw=$(/usr/bin/defaults read -g AppleLanguages 2>/dev/null || true)
    printf '%s\n' "$raw" | awk '
        BEGIN { count = 0; out = "[" }
        {
            gsub(/[()",[:space:]]+/, "", $0)
            if ($0 ~ /^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$/ && count < 4) {
                if (count > 0) out = out ","
                out = out "\"" $0 "\""
                count++
            }
        }
        END { printf "%s]", out }
    '
}

sync_env_align() {
    check_cow_guest_identity
    cfg="$1"
    seq=$(config_json_num "$cfg" "env_audit_seq") || seq=""
    case "$seq" in
        ""|*[!0-9]*) ;;
        *) env_audit_requested_seq=$seq ;;
    esac
    interval=$(config_json_num "$cfg" "env_align_interval_sec") || interval=""
    case "$interval" in
        ""|*[!0-9]*) ;;
        *) env_audit_interval=$interval ;;
    esac

    desired_locale=$(config_json_str "$cfg" "env_locale") || desired_locale=""
    desired_langs=$(config_json_str "$cfg" "env_languages") || desired_langs=""
    desired_country=$(config_json_str "$cfg" "env_country") || desired_country=""
    desired_meas=$(config_json_str "$cfg" "env_measurement") || desired_meas=""
    desired_temp=$(config_json_str "$cfg" "env_temperature") || desired_temp=""
    desired_coll=$(config_json_str "$cfg" "env_collation") || desired_coll=""
    desired_24h=$(config_json_bool "$cfg" "env_force_24h") || desired_24h=""
    env_locale_error=""
    if [ -n "$desired_locale" ]; then
        if valid_apple_locale "$desired_locale"; then
            cur_loc=$(current_apple_locale)
            if [ "$cur_loc" != "$desired_locale" ]; then
                if /usr/bin/defaults write -g AppleLocale -string "$desired_locale" >/dev/null 2>&1; then
                    env_locale_applied="$desired_locale"
                else
                    env_locale_error=apply_locale_failed
                fi
            else
                env_locale_applied="$cur_loc"
            fi
        else
            env_locale_error=invalid_locale
        fi
    fi

    if [ -n "$desired_langs" ]; then
        desired_langs_json="["
        l_first=1
        old_ifs=$IFS
        IFS=','
        for tag in $desired_langs; do
            [ -n "$tag" ] || continue
            if [ "$l_first" -eq 0 ]; then desired_langs_json="$desired_langs_json,"; fi
            desired_langs_json="$desired_langs_json\"$tag\""
            l_first=0
        done
        IFS=$old_ifs
        desired_langs_json="$desired_langs_json]"
        cur_langs_json=$(current_apple_languages_json)
        if [ "$desired_langs_json" != "[]" ] && [ "$cur_langs_json" != "$desired_langs_json" ]; then
            lang_args=$(printf '%s' "$desired_langs" | tr ',' ' ')
            # shellcheck disable=SC2086
            if ! /usr/bin/defaults write -g AppleLanguages -array $lang_args >/dev/null 2>&1; then
                env_locale_error=apply_languages_failed
            fi
        fi
    fi

    case "$desired_country" in
        [A-Z][A-Z])
            cur_c=$(/usr/bin/defaults read -g Country 2>/dev/null || true)
            if [ "$cur_c" != "$desired_country" ]; then
                /usr/bin/defaults write -g Country -string "$desired_country" >/dev/null 2>&1 || true
            fi
            ;;
    esac
    case "$desired_meas" in
        US)
            /usr/bin/defaults write -g AppleMeasurementUnits -string "Inches" >/dev/null 2>&1 || true
            /usr/bin/defaults write -g AppleMetricUnits -bool NO >/dev/null 2>&1 || true
            ;;
        Metric)
            /usr/bin/defaults write -g AppleMeasurementUnits -string "Centimeters" >/dev/null 2>&1 || true
            /usr/bin/defaults write -g AppleMetricUnits -bool YES >/dev/null 2>&1 || true
            ;;
    esac
    case "$desired_temp" in
        Fahrenheit|Celsius)
            /usr/bin/defaults write -g AppleTemperatureUnit -string "$desired_temp" >/dev/null 2>&1 || true
            ;;
    esac
    case "$desired_coll" in
        [a-z][a-z])
            /usr/bin/defaults write -g AppleCollationOrder -string "$desired_coll" >/dev/null 2>&1 || true
            ;;
    esac
    case "$desired_24h" in
        true)
            /usr/bin/defaults write -g AppleICUForce24HourTime -bool YES >/dev/null 2>&1 || true
            ;;
        false)
            /usr/bin/defaults write -g AppleICUForce24HourTime -bool NO >/dev/null 2>&1 || true
            ;;
    esac

    if [ "${timezone_helper_ready:-false}" = "true" ] && [ -n "${TIMEZONE_HELPER:-}" ]; then
        host_unix=$(config_json_num "$cfg" "host_utc_unix") || host_unix=""
        if [ -n "$host_unix" ] && [ "$host_unix" -ge 1700000000 ] 2>/dev/null; then
            guest_unix=$(/bin/date -u +%s 2>/dev/null || printf '0')
            skew=$((host_unix - guest_unix))
            if [ "$skew" -lt 0 ]; then skew=$((-skew)); fi
            if [ "$skew" -gt 15 ] && [ $((guest_unix - clock_sync_last_at)) -ge 120 ]; then
                if /usr/bin/grep -q -- '--sync-clock' "$TIMEZONE_HELPER" 2>/dev/null; then
                    /usr/bin/sudo -n -- "$TIMEZONE_HELPER" --sync-clock "$host_unix" >/dev/null 2>&1 || true
                    clock_sync_last_at=$guest_unix
                fi
            fi
        fi
    fi

    if command -v sync_quarantine_job >/dev/null 2>&1; then
        sync_quarantine_job "$cfg"
    fi
}

collect_keyboards_json() {
    /usr/bin/defaults read com.apple.HIToolbox AppleEnabledInputSources 2>/dev/null | awk '
        BEGIN { count = 0; out = "[" }
        /^[[:space:]]*("Input Mode"|"KeyboardLayout Name"|"Bundle ID")[[:space:]]*=/ {
            sub(/^[^=]*=[[:space:]]*/, "", $0)
            gsub(/[";]/, "", $0)
            gsub(/^[[:space:]]+|[[:space:]]+$/, "", $0)
            val = $0
            if (val != "" && val != "Keyboard Input Source" && length(val) <= 72 && val !~ /[\\"'\''\140$]/ && count < 8) {
                if (count > 0) out = out ","
                out = out "\"" val "\""
                count++
            }
        }
        END { printf "%s]", out }
    '
}

collect_chinese_fonts_json() {
    count=0
    out="["
    for dir in "$HOME/Library/Fonts" "/Library/Fonts"; do
        [ -d "$dir" ] || continue
        for f in "$dir"/*; do
            [ -e "$f" ] || continue
            base=$(/usr/bin/basename "$f" 2>/dev/null || continue)
            matched=0
            safe="$base"
            case "$base" in
                *PingFang*|*Song*|*Hei*|*Kai*|*Fang*|*NotoSansCJK*|*SourceHan*|*SimSun*|*SimHei*|*YaHei*|*Alibaba*|*Harmony*|*MiSans*|*LXGW*|*Hiragino*SC*|*STHeiti*|*STSong*)
                    matched=1
                    ;;
            esac
            case "$base" in
                *[!a-zA-Z0-9._\ -]*)
                    matched=1
                    safe="cjk-nonascii-$((count + 1))"
                    ;;
            esac
            [ "$matched" -eq 1 ] || continue
            if [ "$count" -gt 0 ]; then out="$out,"; fi
            out="$out\"$safe\""
            count=$((count + 1))
            [ "$count" -lt 12 ] || break 2
        done
    done
    printf '%s]' "$out"
}

collect_tool_entry_json() {
    tool="$1"
    paths=""
    versions=""
    p_count=0
    for dir in /opt/homebrew/bin /usr/local/bin "$HOME/.local/bin" "$HOME/.npm-global/bin" "$HOME/.volta/bin" /usr/bin; do
        bin="$dir/$tool"
        [ -x "$bin" ] || continue
        case "$bin" in
            "$HOME"/*) show="~${bin#"$HOME"}" ;;
            *) show="$bin" ;;
        esac
        if [ "$p_count" -gt 0 ]; then paths="$paths,"; fi
        paths="$paths\"$show\""
        ver=$("$bin" --version 2>/dev/null | head -n 1 | tr -cd 'a-zA-Z0-9._/ ()-' | cut -c1-40 || true)
        if [ -z "$ver" ] && [ "$tool" = "node" ]; then
            ver=$("$bin" -v 2>/dev/null | head -n 1 | tr -cd 'a-zA-Z0-9._/ ()-' | cut -c1-40 || true)
        fi
        if [ -n "$ver" ]; then
            case ",$versions," in
                *",\"$ver\","*) ;;
                *)
                    if [ -n "$versions" ]; then versions="$versions,"; fi
                    versions="$versions\"$ver\""
                    ;;
            esac
        fi
        p_count=$((p_count + 1))
        [ "$p_count" -lt 4 ] || break
    done
    if [ "$p_count" -gt 0 ]; then
        printf '{"name":"%s","paths":[%s],"versions":[%s]}' "$tool" "$paths" "$versions"
    fi
}

collect_tools_json() {
    out="["
    first=1
    for tool in claude node npm git; do
        item=$(collect_tool_entry_json "$tool")
        if [ -n "$item" ]; then
            if [ "$first" -eq 0 ]; then out="$out,"; fi
            out="$out$item"
            first=0
        fi
    done
    printf '%s]' "$out"
}

collect_env_leaks_json() {
    out="["
    first=1
    add_leak() {
        case ",$out," in
            *",\"$1\","*) return ;;
        esac
        if [ "$first" -eq 0 ]; then out="$out,"; fi
        out="$out\"$1\""
        first=0
    }
    for name in ANTHROPIC_BASE_URL ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY; do
        val=$(printenv "$name" 2>/dev/null || true)
        if [ -z "$val" ]; then
            val=$(/bin/launchctl getenv "$name" 2>/dev/null || true)
        fi
        if [ -n "$val" ]; then
            add_leak "env:$name"
        fi
        for rc in "$HOME/.zshrc" "$HOME/.zprofile" "$HOME/.bash_profile" "$HOME/.bashrc"; do
            if [ -f "$rc" ] && grep -Eq "^[[:space:]]*(export[[:space:]]+)?$name=" "$rc" 2>/dev/null; then
                add_leak "env:$name"
            fi
        done
    done
    tz_env=$(/bin/launchctl getenv TZ 2>/dev/null || true)
    if [ -z "$tz_env" ]; then
        tz_env=$(printenv TZ 2>/dev/null || true)
    fi
    case "$tz_env" in
        *Shanghai*|*Chongqing*|*Hong_Kong*|*Macau*|PRC) add_leak "env:TZ_CN" ;;
    esac
    for rc in "$HOME/.zshrc" "$HOME/.zprofile" "$HOME/.bash_profile" "$HOME/.bashrc"; do
        [ -f "$rc" ] || continue
        if grep -Eq "^[[:space:]]*(export[[:space:]]+)?TZ=.*(Shanghai|Chongqing|Hong_Kong|Macau|PRC)" "$rc" 2>/dev/null; then
            add_leak "env:TZ_CN"
        fi
        if grep -Eq "^[[:space:]]*(export[[:space:]]+)?(LANG|LC_ALL|LC_CTYPE)=[\"']?(zh_CN|zh_Hans)" "$rc" 2>/dev/null; then
            add_leak "env:LANG_ZH_CN"
        fi
    done
    for var in LANG LC_ALL LC_CTYPE; do
        lval=$(/bin/launchctl getenv "$var" 2>/dev/null || true)
        case "$lval" in
            zh_CN*|zh_Hans*) add_leak "env:LANG_ZH_CN" ;;
        esac
    done
    if [ -z "${REIMS_AGENT_PROCESS:-}" ]; then
        lang_env="${LANG:-${LC_ALL:-}}"
        case "$lang_env" in
            zh_CN*|zh_Hans*) add_leak "env:LANG_ZH_CN" ;;
        esac
    fi
    printf '%s]' "$out"
}

safe_scutil_name() {
    val=$(/usr/sbin/scutil --get "$1" 2>/dev/null || true)
    printf '%s' "$val" | tr -cd 'a-zA-Z0-9._-' | cut -c1-64
}

report_env_audit() {
    [ -n "${REIMS_HOST_URL:-}" ] && [ -n "${REIMS_TOKEN:-}" ] || return 0
    unix_now=$(/bin/date -u +%s 2>/dev/null || printf '0')
    cur_tz=$(current_timezone)
    auto_active=$(/usr/bin/defaults read /Library/Preferences/com.apple.timezone.auto Active 2>/dev/null || true)
    auto_tz=false
    if [ "$auto_active" = "1" ] || [ "$auto_active" = "true" ] || [ "$auto_active" = "YES" ]; then
        auto_tz=true
    fi
    cur_loc=$(current_apple_locale)
    cur_langs=$(current_apple_languages_json)
    kbs=$(collect_keyboards_json)
    fonts=$(collect_chinese_fonts_json)
    tools=$(collect_tools_json)
    leaks=$(collect_env_leaks_json)
    c_name=$(safe_scutil_name ComputerName)
    lh_name=$(safe_scutil_name LocalHostName)
    h_name=$(safe_scutil_name HostName)
    payload=$(printf '{"agent_version":%d,"audit_seq":%s,"guest_unix_sec":%s,"timezone":"%s","auto_timezone":%s,"locale":"%s","languages":%s,"keyboards":%s,"chinese_fonts":%s,"env_leaks":%s,"tool_versions":%s,"computer_name":"%s","local_host_name":"%s","host_name":"%s","locale_applied":"%s","locale_error":"%s"}' \
        ` + strconv.Itoa(CurrentAgentVersion) + ` "$env_audit_requested_seq" "$unix_now" "$cur_tz" "$auto_tz" "$cur_loc" "$cur_langs" "$kbs" "$fonts" "$leaks" "$tools" "$c_name" "$lh_name" "$h_name" "$env_locale_applied" "$env_locale_error")
    /usr/bin/curl -fsS -m 5 -X POST \
        -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "Content-Type: application/json" \
        -d "$payload" \
        "$REIMS_HOST_URL/v1/env-audit" >/dev/null 2>&1 || true
}

maybe_report_env_audit() {
    now_s=$(/bin/date +%s 2>/dev/null || printf '0')
    due=0
    if [ "$env_audit_last_at" -eq 0 ]; then
        due=1
    elif [ "$env_audit_requested_seq" -gt "$env_audit_last_seq" ]; then
        due=1
    elif [ "$env_audit_interval" -gt 0 ] && [ $((now_s - env_audit_last_at)) -ge "$env_audit_interval" ]; then
        due=1
    fi
    if [ "$due" -eq 1 ]; then
        report_env_audit
        env_audit_last_at=$now_s
        env_audit_last_seq=$env_audit_requested_seq
    fi
}
` + guestQuarantineAgent
