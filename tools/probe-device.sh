#!/system/bin/sh
# 在任意已 Root 的小米高通手机上运行（只读探测 + 可选素材采集），用于评估自主移植可行性
#
# 用法：
#   adb push tools/probe-device.sh /data/local/tmp/
#   adb shell su -c "sh /data/local/tmp/probe-device.sh"            # 仅只读探测并打印建议的 devices/<codename>.env
#   adb shell su -c "DUMP=1 sh /data/local/tmp/probe-device.sh"     # 同时导出 boot.img、kernel.config、原厂 .ko 与 INI 到 /data/local/tmp/airdrop-dump-<codename>/

set -eu
unset ASH_STANDALONE

[ "$(id -u)" -eq 0 ] || { echo "请以 root 运行: su -c sh $0" >&2; exit 1; }

DEVICE=$(getprop ro.product.device 2>/dev/null || echo unknown)
MODEL=$(getprop ro.product.model 2>/dev/null || echo unknown)
SOC=$(getprop ro.board.platform 2>/dev/null || echo unknown)
BUILD=$(getprop ro.build.version.incremental 2>/dev/null || echo unknown)
KVER=$(uname -r 2>/dev/null || echo unknown)
KVER_SHORT=$(printf '%s' "$KVER" | sed -E 's/-g[0-9a-f]+.*$/-*/')
SLOT=$(getprop ro.boot.slot_suffix 2>/dev/null || true)

WLAN_MOD=$(awk '/^qca_cld3[^ ]* / {print $1; exit}' /proc/modules || true)
STOCK_QCA=""
if [ -n "$WLAN_MOD" ]; then
    for cand in "/vendor_dlkm/lib/modules/${WLAN_MOD}.ko" "/vendor/lib/modules/${WLAN_MOD}.ko"; do
        [ -f "$cand" ] && { STOCK_QCA="$cand"; break; }
    done
fi

CHIP_NAME=""
STOCK_INI=""
if [ -n "$WLAN_MOD" ]; then
    guess_chip=${WLAN_MOD#qca_cld3_}
    if [ -f "/vendor/firmware/wlan/qca_cld/${guess_chip}/WCNSS_qcom_cfg.ini" ]; then
        CHIP_NAME="$guess_chip"
        STOCK_INI="/vendor/firmware/wlan/qca_cld/${guess_chip}/WCNSS_qcom_cfg.ini"
    else
        STOCK_INI=$(find /vendor/firmware/wlan/qca_cld -maxdepth 2 -name WCNSS_qcom_cfg.ini 2>/dev/null | head -n 1 || true)
        [ -n "$STOCK_INI" ] && CHIP_NAME=$(basename "$(dirname "$STOCK_INI")")
    fi
fi

WONDER_DT=$(ls -d /sys/bus/platform/devices/*wonder* 2>/dev/null | head -n 1 || true)
HAS_MAC80211=$([ -d /sys/module/mac80211 ] && echo yes || echo no)
HAS_CFG80211=$([ -d /sys/module/cfg80211 ] && echo yes || echo no)
HAS_CNSS2=$([ -d /sys/module/cnss2 ] && echo yes || echo no)
HAS_DEV_WLAN=$([ -c /dev/wlan ] && echo yes || echo no)
HAS_VINTF_MATRIX=$(grep -q "com.domestic.xoscomm" /system/etc/vintf/compatibility_matrix*.xml 2>/dev/null && echo yes || echo no)

MISHARE_VER=$(dumpsys package com.miui.mishare.connectivity 2>/dev/null | awk '/versionName=/ {sub(/.*versionName=/, ""); print; exit}' || true)
MISHARE_APK=$(pm path com.miui.mishare.connectivity 2>/dev/null | sed 's/^package://' | head -n 1 || true)
MISHARE_HAS_AIRDROP="unknown"
if [ -n "$MISHARE_APK" ] && command -v unzip >/dev/null 2>&1; then
    if unzip -p "$MISHARE_APK" 'classes*.dex' 2>/dev/null | grep -aq '/proc/sys/net/wonder/wonder_enable'; then
        MISHARE_HAS_AIRDROP="yes"
    else
        MISHARE_HAS_AIRDROP="no"
    fi
fi

CLANG_BANNER=$(cat /proc/version 2>/dev/null || true)

cat <<EOF
============================================================
小米机型 AirDrop（方案 B）移植兼容性探测报告
============================================================
机型代号 (ro.product.device) : $DEVICE
设备型号 (ro.product.model)  : $MODEL
平台代号 (ro.board.platform) : $SOC
系统版本                     : $BUILD
内核版本 (uname -r)          : $KVER
内核编译信息 (/proc/version) : $CLANG_BANNER
------------------------------------------------------------
高通 Wi-Fi 驱动模块          : ${WLAN_MOD:-未检测到 qca_cld3_*（非高通或模块名不同）}
原厂驱动路径                 : ${STOCK_QCA:-未找到}
芯片 INI 目录                : ${CHIP_NAME:-未找到}
原厂 INI 路径                : ${STOCK_INI:-未找到}
/dev/wlan 控制节点           : $HAS_DEV_WLAN
原厂 cnss2 / cfg80211 / mac80211 : $HAS_CNSS2 / $HAS_CFG80211 / $HAS_MAC80211
原厂 Wonder 设备树节点       : ${WONDER_DT:-未检测到（需确认 cnss2 是否带 wonder_comp_ops 或自备 provider）}
系统 VINTF 矩阵含 xoscomm    : $HAS_VINTF_MATRIX
小米互传版本                 : ${MISHARE_VER:-未安装}
小米互传内置 AirDrop 逻辑    : $MISHARE_HAS_AIRDROP
============================================================
EOF

echo ""
echo "建议的 devices/${DEVICE}.env 配置草稿："
cat <<EOF
MODULE_ID=xiaomi_airdrop_${DEVICE}
MODULE_NAME="Xiaomi AirDrop (${DEVICE} / 方案 B)"
AUTHOR=xiaomi-airdrop
TARGET_DEVICE=${DEVICE}
TARGET_KVER_GLOB=${KVER_SHORT}
WLAN_MODNAME=${WLAN_MOD:-<未检测到，请手动填写>}
WLAN_CHIP_NAME=${CHIP_NAME:-<未检测到，请手动填写>}
WLAN_DEFCONFIG=<请核对 MiCode qcacld-3.0/configs/ 对应 defconfig>
WLAN_CTRL_NAME=wlan
STOCK_QCA=${STOCK_QCA:-${WLAN_MOD:+/vendor_dlkm/lib/modules/${WLAN_MOD}.ko}}
STOCK_INI=${STOCK_INI:-${CHIP_NAME:+/vendor/firmware/wlan/qca_cld/${CHIP_NAME}/WCNSS_qcom_cfg.ini}}
EOF

if [ "${DUMP:-0}" != "1" ]; then
    echo ""
    echo "提示：如需自动导出编译与 ABI 核对所需的本机原厂素材，请运行："
    echo "  DUMP=1 sh $0"
    exit 0
fi

OUT="/data/local/tmp/airdrop-dump-${DEVICE}"
rm -rf "$OUT"
mkdir -p "$OUT/vendor_dlkm_modules" "$OUT/system_dlkm_modules"

echo ""
echo "[dump] 正在导出素材到 $OUT ..."
if [ -r /proc/config.gz ]; then
    zcat /proc/config.gz > "$OUT/kernel.config"
    echo "[dump] 已导出 kernel.config"
fi

BOOT_DEV="/dev/block/by-name/boot${SLOT}"
if [ -e "$BOOT_DEV" ]; then
    dd if="$BOOT_DEV" of="$OUT/boot.img" bs=1048576 2>/dev/null
    echo "[dump] 已导出 boot.img ($BOOT_DEV)"
else
    echo "[dump] 警告：未找到 $BOOT_DEV，请手动提取对应 boot.img"
fi

if [ -n "$STOCK_INI" ] && [ -f "$STOCK_INI" ]; then
    cp -f "$STOCK_INI" "$OUT/WCNSS_qcom_cfg.ini"
fi

for d in /vendor_dlkm/lib/modules /vendor/lib/modules; do
    cp -f "$d"/*.ko "$OUT/vendor_dlkm_modules/" 2>/dev/null || true
done
find /system_dlkm/lib/modules -name '*.ko' -exec sh -c 'cp -f "$@" "$0"' "$OUT/system_dlkm_modules/" {} + 2>/dev/null || true

echo "[dump] 完成！请用 adb pull $OUT 拉回电脑后运行 airdrop-kit extract-symvers。"
