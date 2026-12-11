package guesttools

import "strconv"

var guestEnvGuardAgent = `
env_audit_last_at=0
env_audit_last_seq=0
env_audit_requested_seq=0
env_audit_interval=300
env_locale_applied=""
env_locale_error=""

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

valid_apple_locale() {
    case "$1" in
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
    cfg="$1"
    seq=$(config_json_num "$cfg" "env_audit_seq") || seq=""
    case "$seq" in
        ""|*[!0-9]*) ;;
        *) env_audit_requested_seq=$seq ;;
    esac
    interval=$(config_json_num "$cfg" "env_align_interval_sec") || interval=""
    case "$interval" in
        ""|*[!0-9]*|0) ;;
        *) env_audit_interval=$interval ;;
    esac

    desired_locale=$(config_json_str "$cfg" "env_locale") || desired_locale=""
    desired_langs=$(config_json_str "$cfg" "env_languages") || desired_langs=""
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
        first_lang=${desired_langs%%,*}
        cur_first=$(current_apple_languages_json | sed -n 's/^\["\([^"]*\)".*/\1/p')
        if [ -n "$first_lang" ] && [ "$cur_first" != "$first_lang" ]; then
            lang_args=$(printf '%s' "$desired_langs" | tr ',' ' ')
            # shellcheck disable=SC2086
            if ! /usr/bin/defaults write -g AppleLanguages -array $lang_args >/dev/null 2>&1; then
                env_locale_error=apply_languages_failed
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
        /InputSourceKind|KeyboardLayout Name|Input Mode|Bundle ID/ {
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
        for f in "$dir"/*PingFang* "$dir"/*Song* "$dir"/*Hei* "$dir"/*Kai* "$dir"/*Fang* "$dir"/*NotoSansCJK* "$dir"/*SourceHan* "$dir"/*SimSun* "$dir"/*SimHei* "$dir"/*YaHei* "$dir"/*Alibaba* "$dir"/*Harmony* "$dir"/*MiSans* "$dir"/*LXGW*; do
            [ -e "$f" ] || continue
            base=$(/usr/bin/basename "$f" 2>/dev/null || continue)
            case "$base" in
                *[!a-zA-Z0-9._\ -]*) continue ;;
            esac
            if [ "$count" -gt 0 ]; then out="$out,"; fi
            out="$out\"$base\""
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
        if [ -n "$val" ]; then
            add_leak "env:$name"
        fi
        for rc in "$HOME/.zshrc" "$HOME/.zprofile" "$HOME/.bash_profile"; do
            if [ -f "$rc" ] && grep -Eq "^[[:space:]]*(export[[:space:]]+)?$name=" "$rc" 2>/dev/null; then
                add_leak "env:$name"
            fi
        done
    done
    tz_env=$(printenv TZ 2>/dev/null || true)
    case "$tz_env" in
        *Shanghai*|*Chongqing*|*Hong_Kong*|*Macau*|PRC) add_leak "env:TZ_CN" ;;
    esac
    lang_env="${LANG:-${LC_ALL:-}}"
    case "$lang_env" in
        zh_CN*|zh_Hans*) add_leak "env:LANG_ZH_CN" ;;
    esac
    printf '%s]' "$out"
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
    payload=$(printf '{"agent_version":%d,"guest_unix_sec":%s,"timezone":"%s","auto_timezone":%s,"locale":"%s","languages":%s,"keyboards":%s,"chinese_fonts":%s,"env_leaks":%s,"tool_versions":%s,"locale_applied":"%s","locale_error":"%s"}' \
        ` + strconv.Itoa(CurrentAgentVersion) + ` "$unix_now" "$cur_tz" "$auto_tz" "$cur_loc" "$cur_langs" "$kbs" "$fonts" "$leaks" "$tools" "$env_locale_applied" "$env_locale_error")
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
