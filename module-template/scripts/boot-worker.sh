#!/system/bin/sh
# 开机异步工作进程（由 service.sh 脱离终端拉起）：
# 1. 先检查 OTA 内核兼容性与熔断状态，命中立即退避，避免无意义等待
# 2. 等 Android 完全开机并让原厂 Wi-Fi 稳定后再动手，绝不阻塞或影响开机
# 3. 1 次异常重启（panic/硬重启）立即熔断禁用；连续 2 次软失败自动熔断禁用
# 4. 加载成功后继续观察 15 秒稳定性，确认无异常才清除保护标记

trap '' HUP PIPE

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
MODDIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
. "$SCRIPT_DIR/common.sh"

MAX_FAILS=2
ensure_data_dir
rotate_boot_log

trip_circuit_breaker() {
    reason="$1"
    log_msg "触发自动退避熔断：$reason"
    write_atomic "$TRIPPED_FILE" "$reason" || true
    rm -f "$PENDING_FILE" 2>/dev/null || true
    touch "$MODDIR/disable" 2>/dev/null || true
    set_mod_desc "[已自动退避] $reason（保持原厂 Wi-Fi；在 KernelSU 重新启用后再点“执行”可重试）"
    sync_paths "$MODDIR/disable" "$MODDIR/module.prop" "$DATA_DIR" "$MODDIR"
    exit 0
}

handle_soft_failure() {
    trip_reason="$1"
    retry_desc="$2"
    retry_log="${3:-}"
    rm -f "$PENDING_FILE"
    sync_paths "$FAIL_FILE" "$DATA_DIR"
    if [ "$NEXT_FAIL" -ge "$MAX_FAILS" ]; then
        trip_circuit_breaker "$trip_reason"
    fi
    set_mod_desc "$retry_desc"
    [ -n "$retry_log" ] && log_msg "$retry_log"
    exit 1
}

read_fail_count() {
    fc=$(cat "$FAIL_FILE" 2>/dev/null || echo 0)
    case "$fc" in
        ''|*[!0-9]*) fc=0 ;;
    esac
    printf '%s\n' "$fc"
}

if [ -f "$MODDIR/disable" ] || [ -f "$MODDIR/remove" ]; then
    exit 0
fi

compat_rc=0
check_target_compat || compat_rc=$?
case "$compat_rc" in
    0) ;;
    2) trip_circuit_breaker "机型不匹配（当前 ${DEVICE:-unknown}）" ;;
    *) trip_circuit_breaker "系统内核已变更（当前 ${KVER:-unknown}，需重新编译适配）" ;;
esac

CUR_BOOT_ID=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null || echo "unknown")
if [ -f "$PENDING_FILE" ]; then
    PREV_BOOT_ID=$(cat "$PENDING_FILE" 2>/dev/null || true)
    if [ -z "$PREV_BOOT_ID" ] || [ "$PREV_BOOT_ID" = "unknown" ] || [ "$PREV_BOOT_ID" != "$CUR_BOOT_ID" ]; then
        trip_circuit_breaker "检测到上次加载或稳定观察期内发生异常重启，已自动停用保护开机"
    fi
fi

FAIL_COUNT=$(read_fail_count)
if [ "$FAIL_COUNT" -ge "$MAX_FAILS" ]; then
    trip_circuit_breaker "连续 ${FAIL_COUNT} 次加载失败，已自动停用"
fi

log_msg "boot-worker 启动，等待系统开机完成..."
i=0
while [ "$i" -lt 120 ]; do
    [ "$(getprop sys.boot_completed 2>/dev/null || true)" = "1" ] && break
    sleep 1
    i=$((i + 1))
done
if [ "$(getprop sys.boot_completed 2>/dev/null || true)" != "1" ]; then
    log_msg "等待 sys.boot_completed 超时（120s），本次跳过加载以保开机安全"
    exit 0
fi

i=0
while [ "$i" -lt 30 ]; do
    mod_loaded "$WLAN_MODNAME" && [ -c /dev/wlan ] && break
    sleep 1
    i=$((i + 1))
done
sleep 8

if ! acquire_lock 30; then
    log_msg "获取操作锁超时，跳过本次开机自启"
    exit 0
fi
trap 'release_lock' EXIT
trap 'exit 130' INT TERM

if [ -f "$MODDIR/disable" ] || [ -f "$MODDIR/remove" ]; then
    exit 0
fi

FAIL_COUNT=$(read_fail_count)
if [ "$FAIL_COUNT" -ge "$MAX_FAILS" ]; then
    trip_circuit_breaker "连续 ${FAIL_COUNT} 次加载失败，已自动停用"
fi

if is_airdrop_active; then
    clear_breaker_state
    sync_paths "$DATA_DIR"
    set_mod_desc "[运行中] AirDrop 已就绪（保留原厂固件，点“执行”可热恢复原厂）"
    log_msg "检测到 AirDrop 已处于运行状态，无需重复加载"
    exit 0
fi

NEXT_FAIL=$((FAIL_COUNT + 1))
write_atomic "$PENDING_FILE" "$CUR_BOOT_ID" || true
write_atomic "$FAIL_FILE" "$NEXT_FAIL" || true

set_mod_desc "[加载中] 正在切换 AirDrop 驱动（第 ${NEXT_FAIL} 次尝试）..."

if ! /system/bin/sh "$SCRIPT_DIR/load-stack.sh"; then
    handle_soft_failure \
        "连续 ${NEXT_FAIL} 次加载失败（已热回滚原厂 Wi-Fi）" \
        "[已回滚待重试] 本次开机加载失败（已自动回滚原厂 Wi-Fi，再失败 1 次将自动停用）" \
        "本次加载软失败（已回滚原厂，fail_count=$NEXT_FAIL）"
fi

set_mod_desc "[自检中] 驱动与服务已启动，正在进行 15 秒稳定性观察..."
log_msg "进入 15 秒稳定性观察窗口..."
sleep 15

if ! is_airdrop_active || [ ! -c /dev/wlan ]; then
    log_msg "稳定性观察失败（服务或 /dev/wlan 异常），正在热回滚原厂 Wi-Fi..."
    /system/bin/sh "$SCRIPT_DIR/restore-stock.sh" || true
    handle_soft_failure \
        "加载后稳定性自检未通过（已热回滚原厂 Wi-Fi）" \
        "[已回滚] 稳定性自检未通过，已回滚原厂 Wi-Fi"
fi

clear_breaker_state
sync_paths "$DATA_DIR"
set_mod_desc "[运行中] AirDrop 已就绪（保留原厂固件，异常自动退避；点“执行”可热切换）"
log_msg "开机自启与 15 秒稳定性观察全部通过！"
exit 0
