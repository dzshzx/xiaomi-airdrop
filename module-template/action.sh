#!/system/bin/sh
# KernelSU 管理器“执行”按钮：
# - 已在运行时：不重启热还原原厂驱动（暂停 AirDrop）
# - 未运行或已退避时：尝试热加载 AirDrop，仅在成功后清除退避状态并重新启用
unset ASH_STANDALONE
trap '' HUP PIPE

MODDIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$MODDIR/scripts/common.sh"

ensure_data_dir
rotate_boot_log

if ! acquire_lock 15; then
    echo "另一个启停操作正在进行中，请稍后再试。"
    exit 1
fi
PENDING_ARMED=0
on_exit() {
    if [ "$PENDING_ARMED" -eq 1 ]; then
        rm -f "$PENDING_FILE"
        sync_paths "$DATA_DIR"
    fi
    release_lock
}
trap on_exit EXIT
trap 'exit 130' INT TERM

if is_airdrop_active; then
    echo "当前 AirDrop 正在运行，正在不重启热恢复原厂 Wi-Fi 驱动..."
    if /system/bin/sh "$MODDIR/scripts/restore-stock.sh"; then
        set_mod_desc "[已手动暂停] 已热恢复原厂 Wi-Fi 驱动；再次点“执行”可重新开启"
        echo "已热恢复原厂 Wi-Fi 驱动。"
        exit 0
    fi
    echo "热恢复返回异常，请检查日志：$BOOT_LOG（重启手机可 100% 恢复原厂）"
    exit 1
fi

if [ -f "$TRIPPED_FILE" ]; then
    echo "上次退避原因：$(cat "$TRIPPED_FILE" 2>/dev/null || true)"
    echo "正在尝试手动重新开启..."
else
    echo "正在热加载 AirDrop（$TARGET_DEVICE / 方案 B）..."
fi
cur_boot_id=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null || echo "unknown")
write_atomic "$PENDING_FILE" "$cur_boot_id" || true
PENDING_ARMED=1
if /system/bin/sh "$MODDIR/scripts/load-stack.sh"; then
    PENDING_ARMED=0
    clear_breaker_state
    rm -f "$MODDIR/disable"
    sync_paths "$DATA_DIR" "$MODDIR"
    set_mod_desc "[运行中] AirDrop 已就绪（保留原厂固件，点“执行”可热恢复原厂）"
    echo "开启成功！现在可在「小米互传 → 与 Apple 设备互传」中使用。"
else
    PENDING_ARMED=0
    rm -f "$PENDING_FILE"
    sync_paths "$DATA_DIR"
    if [ ! -f "$TRIPPED_FILE" ]; then
        set_mod_desc "[启动失败已回滚] 已自动回滚原厂 Wi-Fi，详见 $BOOT_LOG"
    fi
    echo "开启失败，已自动回滚原厂 Wi-Fi 驱动。详见 $BOOT_LOG"
    exit 1
fi
