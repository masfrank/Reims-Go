package guesttools

const guestQuarantineAgent = `
quarantine_last_job=""

q_json_escape() {
    printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\r\n\t' '   '
}

q_category_paths() {
    case "$1" in
        claude_cli_cache)
            printf '%s\n' ".claude/cache" ".claude/statsig" "Library/Caches/claude-cli-nodejs"
            ;;
        claude_desktop_cache)
            printf '%s\n' \
                "Library/Application Support/Claude/Cache" \
                "Library/Application Support/Claude/Code Cache" \
                "Library/Application Support/Claude/GPUCache" \
                "Library/Application Support/Claude/DawnGraphiteCache" \
                "Library/Application Support/Claude/DawnWebGPUCache" \
                "Library/Caches/com.anthropic.claudefordesktop"
            ;;
        browser_cache)
            printf '%s\n' \
                "Library/Caches/Google/Chrome" \
                "Library/Caches/com.apple.Safari" \
                "Library/Containers/com.apple.Safari/Data/Library/Caches" \
                "Library/Caches/company.thebrowser.Browser" \
                "Library/Caches/com.microsoft.edgemac" \
                "Library/Caches/com.brave.Browser" \
                "Library/Caches/Firefox"
            ;;
        network_url_cache)
            printf '%s\n' "Library/Caches/com.apple.nsurlsessiond" "Library/Caches/CloudKit" "Library/Caches/GeoServices" "Library/Caches/com.apple.networkserviceproxy"
            ;;
    esac
}

q_safe_rel_path() {
    case "$1" in
        ""|/*|~*|*..*|*\\*) return 1 ;;
        *.git*|*Documents*|*Desktop*|*Downloads*|*Projects*|*Workspace*|*.ssh*|*.gnupg*) return 1 ;;
    esac
    case "$1" in
        .claude/cache|.claude/cache/*|.claude/statsig|.claude/statsig/*|\
        Library/Caches/claude-cli-nodejs|Library/Caches/claude-cli-nodejs/*|\
        "Library/Application Support/Claude/Cache"|"Library/Application Support/Claude/Cache/"*|\
        "Library/Application Support/Claude/Code Cache"|"Library/Application Support/Claude/Code Cache/"*|\
        "Library/Application Support/Claude/GPUCache"|"Library/Application Support/Claude/GPUCache/"*|\
        "Library/Application Support/Claude/DawnGraphiteCache"|"Library/Application Support/Claude/DawnGraphiteCache/"*|\
        "Library/Application Support/Claude/DawnWebGPUCache"|"Library/Application Support/Claude/DawnWebGPUCache/"*|\
        Library/Caches/com.anthropic.claudefordesktop|Library/Caches/com.anthropic.claudefordesktop/*|\
        Library/Caches/Google/Chrome|Library/Caches/Google/Chrome/*|\
        Library/Caches/com.apple.Safari|Library/Caches/com.apple.Safari/*|\
        Library/Containers/com.apple.Safari/Data/Library/Caches|Library/Containers/com.apple.Safari/Data/Library/Caches/*|\
        Library/Caches/company.thebrowser.Browser|Library/Caches/company.thebrowser.Browser/*|\
        Library/Caches/com.microsoft.edgemac|Library/Caches/com.microsoft.edgemac/*|\
        Library/Caches/com.brave.Browser|Library/Caches/com.brave.Browser/*|\
        Library/Caches/Firefox|Library/Caches/Firefox/*|\
        Library/Caches/com.apple.nsurlsessiond|Library/Caches/com.apple.nsurlsessiond/*|\
        Library/Caches/CloudKit|Library/Caches/CloudKit/*|\
        Library/Caches/GeoServices|Library/Caches/GeoServices/*|\
        Library/Caches/com.apple.networkserviceproxy|Library/Caches/com.apple.networkserviceproxy/*)
            return 0
            ;;
        *) return 1 ;;
    esac
}

q_no_symlink_components() (
    set -f
    rel="$1"
    [ ! -L "$HOME" ] || return 1
    cur="$HOME"
    old_ifs=$IFS
    IFS='/'
    for part in $rel; do
        [ -n "$part" ] || continue
        cur="$cur/$part"
        if [ -L "$cur" ]; then
            IFS=$old_ifs
            return 1
        fi
    done
    IFS=$old_ifs
    return 0
)

q_run_quarantine() (
    umask 077
    set -f
    q_job="$1"
    q_batch="$2"
    q_cats="$3"
    q_root="$HOME/.reims-quarantine/$q_batch"
    /bin/mkdir -p "$q_root"
    manifest="$q_root/manifest.tsv"
    if [ ! -f "$manifest" ]; then
        : > "$manifest"
    fi
    items_json="["
    first_item=1
    status_val="quarantined"
    err_msg=""
    now_ms=$(( $(/bin/date -u +%s 2>/dev/null || printf '0') * 1000 ))
    old_ifs=$IFS
    IFS=','
    for cat_id in $q_cats; do
        IFS=$old_ifs
        idx=0
        while IFS= read -r rel_p; do
            idx=$((idx + 1))
            q_safe_rel_path "$rel_p" || continue
            src="$HOME/$rel_p"
            [ -e "$src" ] || continue
            q_no_symlink_components "$rel_p" || continue
            kb=$(/usr/bin/du -sk "$src" 2>/dev/null | awk '{print $1}' || printf '0')
            case "$kb" in
                ""|*[!0-9]*) sz=0 ;;
                *) sz=$((kb * 1024)) ;;
            esac
            q_rel=".reims-quarantine/$q_batch/$cat_id/$idx"
            dst="$HOME/$q_rel"
            if [ -e "$dst" ]; then
                q_rel=".reims-quarantine/$q_batch/$cat_id/${idx}-$$"
                dst="$HOME/$q_rel"
            fi
            /bin/mkdir -p "$HOME/.reims-quarantine/$q_batch/$cat_id"
            mv_out=$(/bin/mv "$src" "$dst" 2>&1)
            if [ $? -eq 0 ]; then
                printf '%s\t%s\t%s\t%s\n' "$cat_id" "$rel_p" "$q_rel" "$sz" >> "$manifest"
            else
                status_val="failed"
                [ -n "$err_msg" ] || err_msg=$(printf '%s' "$mv_out" | head -n 1 | cut -c1-160)
            fi
        done <<EOF
$(q_category_paths "$cat_id")
EOF
        IFS=','
    done
    IFS=$old_ifs

    while IFS="$(printf '\t')" read -r r_cat r_rel r_q r_sz; do
        [ -n "$r_cat" ] || continue
        if [ "$first_item" -eq 0 ]; then items_json="$items_json,"; fi
        items_json="$items_json{\"category\":\"$(q_json_escape "$r_cat")\",\"rel_path\":\"$(q_json_escape "$r_rel")\",\"quarantined_path\":\"$(q_json_escape "$r_q")\",\"size_bytes\":${r_sz:-0},\"moved_at\":$now_ms}"
        first_item=0
    done < "$manifest"
    items_json="$items_json]"
    payload=$(printf '{"job_id":"%s","action":"quarantine","batch_id":"%s","status":"%s","error":"%s","items":%s,"reported_at":%s}' \
        "$(q_json_escape "$q_job")" "$(q_json_escape "$q_batch")" "$status_val" "$(q_json_escape "$err_msg")" "$items_json" "$now_ms")
    /usr/bin/curl -fsS -m 5 -X POST \
        -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "Content-Type: application/json" \
        -d "$payload" \
        "$REIMS_HOST_URL/v1/quarantine-result" >/dev/null 2>&1 || true
)

q_run_restore() (
    umask 077
    set -f
    q_job="$1"
    q_batch="$2"
    manifest="$HOME/.reims-quarantine/$q_batch/manifest.tsv"
    now_ms=$(( $(/bin/date -u +%s 2>/dev/null || printf '0') * 1000 ))
    status_val="restored"
    err_msg=""
    if [ ! -f "$manifest" ]; then
        status_val="failed"
        err_msg="quarantine batch manifest missing"
    else
        while IFS="$(printf '\t')" read -r _r_cat r_rel r_q _r_sz; do
            [ -n "$r_rel" ] && [ -n "$r_q" ] || continue
            q_safe_rel_path "$r_rel" || { status_val="failed"; err_msg="unsafe restore path"; continue; }
            q_no_symlink_components "$r_rel" || { status_val="failed"; err_msg="symlink in restore path"; continue; }
            q_no_symlink_components "$r_q" || { status_val="failed"; err_msg="symlink in quarantine path"; continue; }
            src="$HOME/$r_q"
            dst="$HOME/$r_rel"
            [ -e "$src" ] || continue
            if [ -e "$dst" ]; then
                status_val="failed"
                err_msg="restore target already exists"
                continue
            fi
            /bin/mkdir -p "$(/usr/bin/dirname "$dst")"
            mv_out=$(/bin/mv "$src" "$dst" 2>&1)
            if [ $? -ne 0 ]; then
                status_val="failed"
                [ -n "$err_msg" ] || err_msg=$(printf '%s' "$mv_out" | head -n 1 | cut -c1-160)
            fi
        done < "$manifest"
    fi
    payload=$(printf '{"job_id":"%s","action":"restore","batch_id":"%s","status":"%s","error":"%s","reported_at":%s}' \
        "$(q_json_escape "$q_job")" "$(q_json_escape "$q_batch")" "$status_val" "$(q_json_escape "$err_msg")" "$now_ms")
    /usr/bin/curl -fsS -m 5 -X POST \
        -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "Content-Type: application/json" \
        -d "$payload" \
        "$REIMS_HOST_URL/v1/quarantine-result" >/dev/null 2>&1 || true
)

sync_quarantine_job() {
    cfg="$1"
    q_job=$(config_json_str "$cfg" "quarantine_job_id") || return 0
    q_action=$(config_json_str "$cfg" "quarantine_action") || q_action=""
    q_batch=$(config_json_str "$cfg" "quarantine_batch_id") || q_batch=""
    q_cats=$(config_json_str "$cfg" "quarantine_categories") || q_cats=""
    case "$q_job" in
        ""|*[!A-Za-z0-9_-]*) return 0 ;;
    esac
    case "$q_batch" in
        ""|*[!A-Za-z0-9_-]*) return 0 ;;
    esac
    q_state_dir=${APP_DIR:-$HOME/Library/Application Support/ReimsGuestTools}
    q_last_file="$q_state_dir/.reims-quarantine-last-job"
    if [ -z "$quarantine_last_job" ] && [ -r "$q_last_file" ]; then
        quarantine_last_job=$(/bin/cat "$q_last_file" 2>/dev/null || true)
    fi
    [ "$q_job" != "$quarantine_last_job" ] || return 0
    quarantine_last_job="$q_job"
    /bin/mkdir -p "$q_state_dir" 2>/dev/null || true
    printf '%s\n' "$q_job" >"$q_last_file" 2>/dev/null || true
    if [ "$q_action" = "restore" ]; then
        q_run_restore "$q_job" "$q_batch"
    elif [ "$q_action" = "quarantine" ]; then
        q_run_quarantine "$q_job" "$q_batch" "$q_cats"
    fi
}
`
