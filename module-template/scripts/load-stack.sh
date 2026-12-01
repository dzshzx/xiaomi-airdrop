#!/system/bin/sh
# 事务式加载 AirDrop（方案 B）：任一步失败或中断自动热回滚原厂 Wi-Fi 驱动

set -eu
trap '' HUP PIPE

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
MODDIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
. "$SCRIPT_DIR/common.sh"

KO_QCA="$MODDIR/payload/ko/${WLAN_MODNAME}.ko"
KO_WONDER="$MODDIR/payload/ko/wonder.ko"
BIN_XOS="$MODDIR/payload/bin/DomesticXOsComm"
LIB_DIR="$MODDIR/payload/lib64"

SWAP_ACTIVE=0
HAL_RUNNING=0
WIFI_BEFORE=0

fail() {
    log_msg "ERROR: $*"
    printf '[%s][ERROR] %s\n' "$MODULE_ID" "$*" >&2
    exit 1
}

on_exit() {
    rc=$?
    set +e
    trap '' INT TERM
    trap - EXIT
    if [ "$SWAP_ACTIVE" -eq 1 ]; then
        SWAP_ACTIVE=0
        log_msg "加载异常，正在自动热回滚原厂 Wi-Fi 驱动 (HAL_RUNNING=$HAL_RUNNING)..."
        restore_stock_wlan "$WIFI_BEFORE" "$HAL_RUNNING" || true
    fi
    exit "$rc"
}

trap on_exit EXIT
trap 'exit 130' INT TERM

compat_rc=0
check_target_compat || compat_rc=$?
case "$compat_rc" in
    0) ;;
    2) fail "机型不匹配: $DEVICE (预期 $TARGET_DEVICE)" ;;
    *) fail "内核不匹配: $KVER (预期 $TARGET_KVER_GLOB)" ;;
esac

check_airdrop_payload "$KO_QCA" "$KO_WONDER" "$BIN_XOS" "$LIB_DIR" \
    || fail "缺少必要文件: ${MISSING_PAYLOAD:-unknown}"

wifi_is_enabled && WIFI_BEFORE=1
detect_wifi_hal
log_msg "开始热加载 (WIFI_BEFORE=$WIFI_BEFORE, HAL=${WIFI_HAL_SVCS:-无}, SUP=${WIFI_SUPPLICANT_SVCS:-无})"

stop_xos
SWAP_ACTIVE=1
HAL_RUNNING=1

disable_wifi_and_stop_hal
HAL_RUNNING=0
unload_wlan_modules 1 || fail "无法卸载原厂 $WLAN_MODNAME（可能仍有进程占用 wlan0）"

mount_tmp_ini || log_msg "警告：绑定挂载临时 WCNSS_qcom_cfg.ini 失败"

ins_rc=0
insmod_airdrop_modules "$KO_QCA" "$KO_WONDER" || ins_rc=$?
case "$ins_rc" in
    0) ;;
    1) fail "insmod ${WLAN_MODNAME}.ko 失败" ;;
    *) fail "insmod wonder.ko 失败" ;;
esac

i=0
while [ "$i" -lt 10 ]; do
    [ -c /dev/wlan ] && [ -f "$WONDER_SYSCTL" ] && break
    sleep 0.3
    i=$((i + 1))
done
[ -c /dev/wlan ] || fail "加载后未生成 /dev/wlan"
[ -f "$WONDER_SYSCTL" ] || fail "加载后未生成 $WONDER_SYSCTL"
[ "$(cat "$WONDER_SYSCTL" 2>/dev/null || echo 0)" = "1" ] || fail "$WONDER_SYSCTL 不为 1"

HAL_RUNNING=1
restart_hal_and_wifi "$WIFI_BEFORE"

if [ "$WIFI_BEFORE" -eq 1 ]; then
    wait_until 15 1 wifi_is_enabled || fail "恢复 Wi-Fi HAL 后 Wi-Fi 未能在 15 秒内重新开启"
fi

patch_airdrop_sepolicy
start_xos "$BIN_XOS" "$LIB_DIR"

wait_until 10 0.5 xos_service_found || fail "DomesticXOsComm 未能成功注册 AIDL 服务 ($XOS_SERVICE)"

SWAP_ACTIVE=0

am force-stop com.miui.mishare.connectivity >/dev/null 2>&1 || true

log_msg "热加载成功：wonder_enable=1，/dev/wlan 就绪，$XOS_SERVICE=found"
exit 0
