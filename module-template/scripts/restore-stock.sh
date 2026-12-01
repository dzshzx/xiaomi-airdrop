#!/system/bin/sh
# 不重启即热恢复原厂 Wi-Fi 驱动，并停止 DomesticXOsComm

set -eu
trap '' HUP PIPE

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
MODDIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
. "$SCRIPT_DIR/common.sh"

WIFI_BEFORE=1
wifi_is_enabled || WIFI_BEFORE=0
detect_wifi_hal
log_msg "开始热恢复原厂驱动 (WIFI_BEFORE=$WIFI_BEFORE, HAL=${WIFI_HAL_SVCS:-无})"

set +e
trap '' INT TERM
rc=0
restore_stock_wlan "$WIFI_BEFORE" 1 || rc=$?
am force-stop com.miui.mishare.connectivity >/dev/null 2>&1 || true
if [ "$rc" -eq 0 ]; then
    log_msg "已热恢复原厂 Wi-Fi 驱动与服务"
else
    log_msg "热恢复原厂驱动出现部分异常 (rc=$rc)"
fi
exit "$rc"
