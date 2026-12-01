#!/system/bin/sh
# 小米高通机型 AirDrop（方案 B）参数化公共底层原语（由 device.env 驱动）

# 避免 KernelSU 的 ASH_STANDALONE=1 导致 BusyBox applet 覆盖 /system/bin toybox（id -Z / ps -AZ 等）；
# 安装阶段（MODPATH 已由安装器设置，customize.sh 直接被 source）保持安装器自带 BusyBox 环境不变。
[ -z "${MODPATH:-}" ] && unset ASH_STANDALONE

case ":$PATH:" in
    *:/data/adb/ksu/bin:*) ;;
    *) export PATH="/data/adb/ksu/bin:/data/adb/magisk:/system/bin:/vendor/bin:$PATH" ;;
esac

# 加载机型配置（由 pack-module 按 devices/<codename>.env 生成）
if [ -n "${MODDIR:-}" ] && [ -f "$MODDIR/device.env" ]; then
    . "$MODDIR/device.env"
fi

MODULE_ID="${MODULE_ID:-xiaomi_airdrop}"
TARGET_DEVICE="${TARGET_DEVICE:-}"
TARGET_KVER_GLOB="${TARGET_KVER_GLOB:-}"
WLAN_MODNAME="${WLAN_MODNAME:-}"
WLAN_CHIP_NAME="${WLAN_CHIP_NAME:-}"
STOCK_QCA="${STOCK_QCA:-${WLAN_MODNAME:+/vendor_dlkm/lib/modules/${WLAN_MODNAME}.ko}}"
STOCK_INI="${STOCK_INI:-${WLAN_CHIP_NAME:+/vendor/firmware/wlan/qca_cld/${WLAN_CHIP_NAME}/WCNSS_qcom_cfg.ini}}"

DATA_DIR="${DATA_DIR:-/data/adb/${MODULE_ID}}"
BOOT_LOG="$DATA_DIR/boot.log"
LOG_XOS="${LOG_XOS:-$DATA_DIR/xos.log}"
PENDING_FILE="$DATA_DIR/pending_boot_id"
FAIL_FILE="$DATA_DIR/fail_count"
TRIPPED_FILE="$DATA_DIR/tripped_reason"

# 易失运行时协调状态放在 /dev tmpfs，重启自动清空
LOCK_DIR="/dev/airdrop.lock"
PID_XOS="/dev/airdrop_xos.pid"
TMP_INI="/dev/airdrop_WCNSS_qcom_cfg.ini"

XOS_SERVICE="com.domestic.xoscomm.IDomesticXOsComm/default"
WONDER_SYSCTL="/proc/sys/net/wonder/wonder_enable"

WIFI_HAL_SVCS=""
WIFI_SUPPLICANT_SVCS=""
DEVICE=""
KVER=""
MISSING_PAYLOAD=""

ensure_data_dir() {
    [ -d "$DATA_DIR" ] || mkdir -p "$DATA_DIR" 2>/dev/null || true
    chmod 0700 "$DATA_DIR" 2>/dev/null || true
}

rotate_boot_log() {
    local lines
    [ "${AIRDROP_LOG_STDOUT:-0}" = "1" ] && return 0
    [ -f "$BOOT_LOG" ] || return 0
    lines=$(wc -l < "$BOOT_LOG" 2>/dev/null || echo 0)
    if [ "${lines:-0}" -gt 400 ]; then
        tail -n 300 "$BOOT_LOG" > "$BOOT_LOG.tmp" 2>/dev/null && mv -f "$BOOT_LOG.tmp" "$BOOT_LOG" 2>/dev/null || true
    fi
}

log_msg() {
    local ts
    if [ "${AIRDROP_LOG_STDOUT:-0}" = "1" ]; then
        printf '[airdrop] %s\n' "$*"
        return 0
    fi
    [ -d "$DATA_DIR" ] || ensure_data_dir
    ts=$(date '+%Y-%m-%d %H:%M:%S' 2>/dev/null || echo "boot")
    printf '[%s] %s\n' "$ts" "$*" >> "$BOOT_LOG" 2>/dev/null || true
}

sync_paths() {
    local p sync_failed=0
    if command -v fsync >/dev/null 2>&1; then
        for p in "$@"; do
            [ -e "$p" ] || continue
            fsync "$p" >/dev/null 2>&1 || sync_failed=1
        done
        [ "$sync_failed" -eq 0 ] && return 0
    fi
    sync
}

write_atomic() {
    local target="$1" val="$2" dir tmp
    dir=$(dirname -- "$target")
    [ -d "$dir" ] || mkdir -p "$dir" 2>/dev/null || true
    tmp="$target.tmp.$$"
    printf '%s\n' "$val" > "$tmp" || { rm -f "$tmp" 2>/dev/null || true; return 1; }
    sync_paths "$tmp"
    mv -f "$tmp" "$target" || { rm -f "$tmp" 2>/dev/null || true; return 1; }
    sync_paths "$dir"
}

clear_breaker_state() {
    rm -f "$PENDING_FILE" "$FAIL_FILE" "$TRIPPED_FILE"
}

set_mod_desc() {
    local desc="$1" tmp
    [ -n "${MODDIR:-}" ] || return 0
    [ -f "$MODDIR/module.prop.base" ] || return 0
    tmp="$MODDIR/module.prop.tmp"
    {
        cat "$MODDIR/module.prop.base"
        printf 'description=%s\n' "$desc"
    } > "$tmp" 2>/dev/null && mv -f "$tmp" "$MODDIR/module.prop" 2>/dev/null || rm -f "$tmp" 2>/dev/null || true
}

# 校验机型与内核版本：返回 0 匹配，返回 2 机型不匹配，返回 3 内核不匹配
check_target_compat() {
    DEVICE=$(getprop ro.product.device 2>/dev/null || true)
    KVER=$(uname -r 2>/dev/null || true)
    if [ -z "$TARGET_DEVICE" ] || [ "$DEVICE" != "$TARGET_DEVICE" ]; then
        return 2
    fi
    [ -n "$TARGET_KVER_GLOB" ] || return 3
    case "$KVER" in
        $TARGET_KVER_GLOB) ;;
        *) return 3 ;;
    esac
    return 0
}

check_airdrop_payload() {
    local ko_qca="$1" ko_wonder="$2" bin_xos="$3" lib_dir="$4" f
    MISSING_PAYLOAD=""
    for f in "$ko_qca" "$ko_wonder" "$bin_xos" \
             "$lib_dir/libxos.so" "$lib_dir/com.domestic.xoscomm-V1-ndk.so" \
             "$lib_dir/libev.so" "$lib_dir/libxos_novintf.so"; do
        if [ ! -f "$f" ]; then
            MISSING_PAYLOAD="$f"
            return 1
        fi
    done
    return 0
}

read_valid_pid() {
    local pid
    pid=$(cat "$1" 2>/dev/null || true)
    case "$pid" in
        ''|*[!0-9]*|0|1) return 1 ;;
    esac
    printf '%s\n' "$pid"
}

wait_until() {
    local tries="$1" interval="$2" i=0
    shift 2
    while [ "$i" -lt "$tries" ]; do
        "$@" && return 0
        sleep "$interval" || true
        i=$((i + 1))
    done
    return 1
}

acquire_lock() {
    local max_wait="${1:-30}" i=0 empty_cnt=0 owner
    while ! mkdir "$LOCK_DIR" 2>/dev/null; do
        owner=$(read_valid_pid "$LOCK_DIR/pid" || true)
        if [ -n "$owner" ]; then
            empty_cnt=0
            if ! kill -0 "$owner" 2>/dev/null; then
                rm -rf "$LOCK_DIR" 2>/dev/null || true
            fi
        else
            empty_cnt=$((empty_cnt + 1))
            if [ "$empty_cnt" -ge 3 ]; then
                rm -rf "$LOCK_DIR" 2>/dev/null || true
                empty_cnt=0
            fi
        fi
        i=$((i + 1))
        [ "$i" -ge "$max_wait" ] && return 1
        sleep 1
    done
    printf '%s\n' "$$" > "$LOCK_DIR/pid" 2>/dev/null || true
    return 0
}

release_lock() {
    local owner
    owner=$(cat "$LOCK_DIR/pid" 2>/dev/null || true)
    if [ "$owner" = "$$" ]; then
        rm -rf "$LOCK_DIR" 2>/dev/null || true
    fi
}

mod_loaded() {
    [ -n "${1:-}" ] && [ -d "/sys/module/$1" ]
}

xos_service_found() {
    service check "$XOS_SERVICE" 2>/dev/null | grep -q ": found"
}

is_airdrop_active() {
    mod_loaded wonder || return 1
    [ -f "$WONDER_SYSCTL" ] || return 1
    xos_service_found
}

wifi_is_enabled() {
    local out
    out=$(cmd wifi status 2>/dev/null || true)
    case "$out" in
        *"Wifi is enabled"*) return 0 ;;
        *"Wifi is disabled"*) return 1 ;;
    esac
    dumpsys wifi 2>/dev/null | grep -q "Wi-Fi is enabled"
}

wifi_is_disabled() {
    local out
    out=$(cmd wifi status 2>/dev/null || true)
    case "$out" in
        *"Wifi is disabled"*) return 0 ;;
        *"Wifi is enabled"*) return 1 ;;
    esac
    ! ip link show wlan0 2>/dev/null | grep -q "UP"
}

detect_wifi_hal() {
    local running item svc
    WIFI_HAL_SVCS=""
    WIFI_SUPPLICANT_SVCS=""
    running=$(getprop 2>/dev/null | awk '
        /^\[init\.svc\./ && /\]: \[running\]$/ {
            s = $0
            sub(/^\[init\.svc\./, "", s)
            sub(/\]: \[running\]$/, "", s)
            if (s ~ /wpa_supplicant/) {
                print "SUP:" s
            } else if (s ~ /wifi/ && s !~ /wificond/ && (s ~ /hal/ || s ~ /service/)) {
                print "HAL:" s
            }
        }
    ' || true)
    for item in $running; do
        case "$item" in
            HAL:*)
                svc=${item#HAL:}
                WIFI_HAL_SVCS="${WIFI_HAL_SVCS:+$WIFI_HAL_SVCS }$svc"
                ;;
            SUP:*)
                svc=${item#SUP:}
                WIFI_SUPPLICANT_SVCS="${WIFI_SUPPLICANT_SVCS:+$WIFI_SUPPLICANT_SVCS }$svc"
                ;;
        esac
    done
}

start_xos() {
    local bin_xos="$1" lib_dir="$2" log_dir supervisor_cmd detach
    chmod 0755 "$bin_xos" 2>/dev/null || true
    log_dir=$(dirname -- "$LOG_XOS")
    [ -d "$log_dir" ] || mkdir -p "$log_dir" 2>/dev/null || true
    : > "$LOG_XOS"
    rm -f "$PID_XOS" 2>/dev/null || true
    supervisor_cmd='printf "%s\n" "$$" > "$4"; trap "exit 0" TERM INT HUP; while true; do LD_PRELOAD="$1" LD_LIBRARY_PATH="$2" "$3"; sleep 0.5; done'
    detach=nohup
    command -v setsid >/dev/null 2>&1 && detach=setsid
    "$detach" /system/bin/sh -c "$supervisor_cmd" _ "$lib_dir/libxos_novintf.so" "$lib_dir" "$bin_xos" "$PID_XOS" </dev/null >>"$LOG_XOS" 2>&1 &
    [ -f "$PID_XOS" ] || printf '%s\n' "$!" > "$PID_XOS" 2>/dev/null || true
}

stop_xos() {
    local had_proc=0 old_pid="" alive i
    if [ -f "$PID_XOS" ]; then
        old_pid=$(read_valid_pid "$PID_XOS" || true)
        if [ -n "$old_pid" ]; then
            kill -TERM "-$old_pid" 2>/dev/null || kill -TERM "$old_pid" 2>/dev/null || true
            had_proc=1
        fi
        rm -f "$PID_XOS" 2>/dev/null || true
    fi
    if pkill -x DomesticXOsComm 2>/dev/null; then
        had_proc=1
    fi
    [ "$had_proc" -eq 0 ] && return 0

    alive=1
    i=0
    while [ "$i" -lt 10 ]; do
        alive=0
        if [ -n "$old_pid" ] && kill -0 "$old_pid" 2>/dev/null; then
            alive=1
        elif pgrep -x DomesticXOsComm >/dev/null 2>&1; then
            alive=1
        fi
        [ "$alive" -eq 0 ] && break
        sleep 0.2 || true
        i=$((i + 1))
    done
    if [ "$alive" -eq 1 ]; then
        if [ -n "$old_pid" ]; then
            kill -9 "-$old_pid" 2>/dev/null || kill -9 "$old_pid" 2>/dev/null || true
        fi
        pkill -9 -x DomesticXOsComm 2>/dev/null || true
        sleep 0.2 || true
    fi
}

unmount_tmp_ini() {
    [ -n "${STOCK_INI:-}" ] && umount "$STOCK_INI" 2>/dev/null || true
    rm -f "$TMP_INI" 2>/dev/null || true
}

mount_tmp_ini() {
    local tmp_new="$TMP_INI.new"
    [ -f "$STOCK_INI" ] || return 0
    unmount_tmp_ini
    awk '
        BEGIN { set = 0; cr = "" }
        {
            line = $0
            if (substr(line, length(line), 1) == "\r") {
                cr = "\r"
                line = substr(line, 1, length(line) - 1)
            }
            if (line ~ /^monitor_mode_concurrency=/) {
                if (!set) {
                    print "monitor_mode_concurrency=1" cr
                    set = 1
                }
                next
            }
            if (line == "END" && !set) {
                print "monitor_mode_concurrency=1" cr
                set = 1
            }
            print $0
        }
        END {
            if (!set) {
                print "monitor_mode_concurrency=1" cr
            }
        }
    ' "$STOCK_INI" > "$tmp_new" || { rm -f "$tmp_new" 2>/dev/null || true; return 1; }
    mv -f "$tmp_new" "$TMP_INI" || { rm -f "$tmp_new" 2>/dev/null || true; return 1; }
    grep -q '^monitor_mode_concurrency=1' "$TMP_INI" || return 1
    chmod 0644 "$TMP_INI" 2>/dev/null || true
    chcon u:object_r:vendor_firmware_file:s0 "$TMP_INI" 2>/dev/null || true
    mount -o bind "$TMP_INI" "$STOCK_INI"
}

disable_wifi_and_stop_hal() {
    local i svc ref
    if mod_loaded wonder; then
        rmmod wonder 2>/dev/null || true
    fi

    cmd wifi set-wifi-enabled disabled >/dev/null 2>&1 || svc wifi disable || true
    wait_until 20 0.5 wifi_is_disabled || true

    for svc in $WIFI_SUPPLICANT_SVCS $WIFI_HAL_SVCS; do
        stop "$svc" || true
    done
    if [ -n "$WIFI_HAL_SVCS$WIFI_SUPPLICANT_SVCS" ]; then
        sleep 1 || true
    fi

    i=0
    while [ "$i" -lt 15 ]; do
        ref=$(cat "/sys/module/$WLAN_MODNAME/refcnt" 2>/dev/null || echo 0)
        [ "$ref" = "0" ] && break
        sleep 0.3 || true
        i=$((i + 1))
    done
}

restart_hal_and_wifi() {
    local restore_wifi="${1:-1}" svc
    for svc in $WIFI_HAL_SVCS; do
        start "$svc" || true
    done
    [ -n "$WIFI_HAL_SVCS" ] && sleep 1 || true
    if [ "$restore_wifi" -eq 1 ]; then
        cmd wifi set-wifi-enabled enabled >/dev/null 2>&1 || svc wifi enable || true
    fi
}

unload_wlan_modules() {
    local fatal="${1:-1}" mod rc=0
    for mod in wonder "$WLAN_MODNAME"; do
        [ -n "$mod" ] || continue
        if mod_loaded "$mod" && ! rmmod "$mod"; then
            [ "$fatal" = "1" ] && return 1
            log_msg "警告：rmmod $mod 失败"
            rc=1
        fi
    done
    return "$rc"
}

load_stock_qca() {
    [ -n "$WLAN_MODNAME" ] || return 1
    mod_loaded "$WLAN_MODNAME" && return 0
    { [ -n "$STOCK_QCA" ] && [ -f "$STOCK_QCA" ] && insmod "$STOCK_QCA"; } || modprobe -d /vendor_dlkm/lib/modules "$WLAN_MODNAME"
}

restore_stock_wlan() {
    local wifi_before="${1:-1}" stop_hal="${2:-1}" rc=0
    stop_xos
    if [ "$stop_hal" -eq 1 ]; then
        disable_wifi_and_stop_hal
    fi
    unload_wlan_modules 0 || rc=1
    unmount_tmp_ini
    if ! load_stock_qca; then
        log_msg "警告：加载原厂 $WLAN_MODNAME 失败（重启可彻底恢复）"
        rc=1
    fi
    restart_hal_and_wifi "$wifi_before"
    return "$rc"
}

insmod_airdrop_modules() {
    local ko_qca="$1" ko_wonder="$2"
    insmod "$ko_qca" \
        passthru_fwtype=7 \
        passthru_ndi_peer=1 \
        passthru_ndi_no_up=1 \
        passthru_ndi_fw_authorize=0 \
        passthru_ht=1 \
        passthru_mon_rings=0 \
        passthru_dry_run=0 \
        passthru_mgmt_bridge=1 \
        passthru_aux_monitor=1 \
        passthru_awdl_wmi_raw=1 \
        passthru_awdl_addba=1 \
        passthru_awdl_native_rx=1 \
        passthru_awdl_target_auto=1 \
        passthru_awdl_target_enable=1 \
        passthru_awdl_target_auth=2 \
        passthru_native_data_rx=1 \
        passthru_awdl_backpressure=1 \
        passthru_awdl_raw_rx=1 \
        passthru_awdl_rate_mbps=54 \
        passthru_awdl_host_seq=1 \
        passthru_awdl_rx_dedup=1 \
        passthru_awdl_attempts=3 \
        passthru_awdl_rx_auto=1 \
        passthru_awdl_rx_rearm=1 \
        passthru_sta_coexist=2 \
        passthru_sta_regular_rx=1 \
        passthru_sta_action_rx=1 \
        passthru_pas_discovery_actions=1 || return 1

    insmod "$ko_wonder" physical_name=wondertap0 virtual_name=wonder0 || return 2
    return 0
}

find_sepolicy_tool() {
    local cand
    for cand in /data/adb/ksud /data/adb/ksu/bin/ksud ksud /data/adb/magisk/magiskpolicy magiskpolicy; do
        if [ -x "$cand" ] || command -v "$cand" >/dev/null 2>&1; then
            printf '%s\n' "$cand"
            return 0
        fi
    done
    return 1
}

patch_airdrop_sepolicy() {
    local tool cur_ctx cur_dom dom app_doms mishare_dom d app rules ps_bin
    tool=$(find_sepolicy_tool || true)
    if [ -z "$tool" ]; then
        log_msg "警告：未找到 ksud 或 magiskpolicy，跳过 SELinux 规则注入"
        return 0
    fi

    cur_ctx=$(tr -d '\0' < /proc/self/attr/current 2>/dev/null || /system/bin/id -Z 2>/dev/null || true)
    cur_dom=$(printf '%s\n' "$cur_ctx" | awk -F: '{print $3}')
    dom="${cur_dom:-ksu}"

    app_doms="platform_app platform_app_36 system_app priv_app untrusted_app"
    ps_bin="ps"
    [ -x /system/bin/ps ] && ps_bin="/system/bin/ps"
    mishare_dom=$("$ps_bin" -AZ 2>/dev/null | awk '/com\.miui\.mishare\.connectivity/ {split($1,a,":"); if (a[3]!="") print a[3]}' | sort -u || true)
    for d in $mishare_dom; do
        case " $app_doms " in
            *" $d "*) ;;
            *) app_doms="$app_doms $d" ;;
        esac
    done

    set -- "allow $dom default_android_service service_manager { add find }"
    for app in $app_doms; do
        set -- "$@" \
            "allow $app $dom binder { call transfer }" \
            "allow $dom $app binder { call transfer }" \
            "allow $app $dom fd use" \
            "allow $dom $app fd use" \
            "allow $app default_android_service service_manager find" \
            "allow $app proc_net file { read open getattr }"
    done

    case "$tool" in
        *ksud)
            rules=$(printf '%s\n' "$@")
            "$tool" sepolicy patch "$rules" >/dev/null 2>&1 || log_msg "警告：ksud sepolicy patch 部分规则返回非零"
            ;;
        *magiskpolicy)
            "$tool" --live "$@" >/dev/null 2>&1 || log_msg "警告：magiskpolicy 部分规则返回非零"
            ;;
    esac
}
