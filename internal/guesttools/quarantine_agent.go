package guesttools

const guestQuarantineAgent = `
quarantine_last_job=""

q_json_escape() {
    printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'
}

q_category_paths() {
    case "$1" in
        claude_cli_cache)
            printf '%s\n' ".claude/cache" ".claude/statsig" ".claude/todos"
            ;;
        claude_desktop_cache)
            printf '%s\n' "Library/Application Support/Claude/Cache" "Library/Application Support/Claude/Code Cache" "Library/Application Support/Claude/GPUCache" "Library/Caches/com.anthropic.claudefordesktop"
            ;;
        browser_cache)
            printf '%s\n' "Library/Caches/Google/Chrome" "Library/Caches/com.apple.Safari" "Library/Caches/company.thebrowser.Browser" "Library/Caches/Firefox"
            ;;
        network_url_cache)
            printf '%s\n' "Library/Caches/com.apple.nsurlsessiond" "Library/Caches/CloudKit" "Library/Caches/GeoServices" "Library/Caches/com.apple.networkserviceproxy"
            ;;
    esac
}

q_safe_rel_path() {
    case "$1" in
        ""|/*|~*|*..*) return 1 ;;
        *.git*|*Documents*|*Desktop*|*Downloads*|*Projects*|*Workspace*) return 1 ;;
    esac
    return 0
}

q_run_quarantine() {
    q_job="$1"
    q_batch="$2"
    q_cats="$3"
    q_root="$HOME/.reims-quarantine/$q_batch"
    /bin/mkdir -p "$q_root"
    manifest="$q_root/manifest.tsv"
    : > "$manifest"
    items_json="["
    first_item=1
    now_ms=$(( $(/bin/date -u +%s 2>/dev/null || printf '0') * 1000 ))
    old_ifs=$IFS
    IFS=','
    for cat_id in $q_cats; do
        IFS=$old_ifs
        idx=0
        q_category_paths "$cat_id" | while IFS= read -r rel_p; do
            idx=$((idx + 1))
            q_safe_rel_path "$rel_p" || continue
            src="$HOME/$rel_p"
            [ -e "$src" ] || continue
            [ ! -L "$src" ] || continue
            kb=$(/usr/bin/du -sk "$src" 2>/dev/null | awk '{print $1}' || printf '0')
            case "$kb" in
                ""|*[!0-9]*) sz=0 ;;
                *) sz=$((kb * 1024)) ;;
            esac
            q_rel=".reims-quarantine/$q_batch/$cat_id/$idx"
            dst="$HOME/$q_rel"
            /bin/mkdir -p "$HOME/.reims-quarantine/$q_batch/$cat_id"
            if /bin/mv "$src" "$dst" 2>/dev/null; then
                printf '%s\t%s\t%s\t%s\n' "$cat_id" "$rel_p" "$q_rel" "$sz" >> "$manifest"
            fi
        done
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
    payload=$(printf '{"job_id":"%s","action":"quarantine","batch_id":"%s","status":"quarantined","items":%s,"reported_at":%s}' \
        "$(q_json_escape "$q_job")" "$(q_json_escape "$q_batch")" "$items_json" "$now_ms")
    /usr/bin/curl -fsS -m 5 -X POST \
        -H "Authorization: Bearer $REIMS_TOKEN" \
        -H "Content-Type: application/json" \
        -d "$payload" \
        "$REIMS_HOST_URL/v1/quarantine-result" >/dev/null 2>&1 || true
}

q_run_restore() {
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
            q_safe_rel_path "$r_rel" || continue
            src="$HOME/$r_q"
            dst="$HOME/$r_rel"
            [ -e "$src" ] || continue
            if [ -e "$dst" ]; then
                status_val="failed"
                err_msg="restore target already exists"
                continue
            fi
            /bin/mkdir -p "$(/usr/bin/dirname "$dst")"
            if ! /bin/mv "$src" "$dst" 2>/dev/null; then
                status_val="failed"
                err_msg="restore move failed"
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
}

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
    [ "$q_job" != "$quarantine_last_job" ] || return 0
    quarantine_last_job="$q_job"
    if [ "$q_action" = "restore" ]; then
        q_run_restore "$q_job" "$q_batch"
    elif [ "$q_action" = "quarantine" ]; then
        q_run_quarantine "$q_job" "$q_batch" "$q_cats"
    fi
}
`
