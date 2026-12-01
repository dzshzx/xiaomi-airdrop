#!/system/bin/sh
# 安装期安全预检：仅允许在 device.env 指定的目标机型与目标内核上安装
MODDIR="$MODPATH"
. "$MODPATH/scripts/common.sh"

compat_rc=0
check_target_compat || compat_rc=$?
ui_print "- 设备: ${DEVICE:-unknown} (目标: $TARGET_DEVICE)"
ui_print "- 内核: ${KVER:-unknown} (目标: $TARGET_KVER_GLOB)"

case "$compat_rc" in
    0) ;;
    2) abort "! 机型不匹配（仅支持 $TARGET_DEVICE，当前为 ${DEVICE:-unknown}），已中止安装。" ;;
    *) abort "! 内核版本不匹配（本模块针对 $TARGET_KVER_GLOB 编译，当前为 ${KVER:-unknown}），已中止安装。" ;;
esac

ui_print "- 设置模块文件权限..."
set_perm_recursive "$MODPATH" 0 0 0755 0644
set_perm "$MODPATH/service.sh" 0 0 0755
set_perm "$MODPATH/action.sh" 0 0 0755
set_perm "$MODPATH/uninstall.sh" 0 0 0755
set_perm_recursive "$MODPATH/scripts" 0 0 0755 0755
set_perm "$MODPATH/payload/bin/DomesticXOsComm" 0 0 0755

ensure_data_dir
clear_breaker_state

ui_print "- 安装完成：不修改 /vendor 或 /boot 分区，开机完成后异步加载，异常自动退避回原厂。"
