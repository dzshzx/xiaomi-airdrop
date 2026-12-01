#!/system/bin/sh
# 卸载模块时清理持久状态与临时文件（KernelSU 在下次开机时执行，此时原厂驱动已生效）
MODDIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
if [ -f "$MODDIR/scripts/common.sh" ]; then
    . "$MODDIR/scripts/common.sh"
    unmount_tmp_ini
    [ -n "${MODULE_ID:-}" ] && rm -rf "$DATA_DIR"
    rm -rf "$LOCK_DIR"
    rm -f "$PID_XOS"
else
    [ -f "$MODDIR/device.env" ] && . "$MODDIR/device.env"
    [ -n "${STOCK_INI:-}" ] && umount "$STOCK_INI" 2>/dev/null || true
    rm -rf "/data/adb/${MODULE_ID:-xiaomi_airdrop}" /dev/airdrop.lock
    rm -f /dev/airdrop_WCNSS_qcom_cfg.ini /dev/airdrop_xos.pid
fi
