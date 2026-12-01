#!/usr/bin/env bash
# 面向任意小米高通机型的通用构建脚本（由 devices/<codename>.env 驱动）
#
# 用法：
#   CLANG_BIN=/path/to/clang-r536225/bin \
#   GKI_SRC=/path/to/gki-kernel-src \
#   KBUILD_OUT=/path/to/kbuild-out \
#   WLAN_SRC=/path/to/patched-qcacld-3.0 \
#   VENDOR_INC=/path/to/vendor-include \
#   DATAIPA_SRC=/path/to/dataipa \
#   SYMVERS=/path/to/Module.symvers \
#   OUT_KO_DIR=/path/to/out/ko \
#   bash tools/build-ko.sh devices/pudding.env

set -euo pipefail

if [ $# -lt 1 ]; then
    echo "用法: bash tools/build-ko.sh <devices/<codename>.env>" >&2
    exit 2
fi

REPO_ROOT=$(cd "$(dirname "$0")/.." && pwd)
ENV_FILE="$1"
case "$ENV_FILE" in
    */*) ;;
    *) ENV_FILE="./$ENV_FILE" ;;
esac
# shellcheck disable=SC1090
. "$ENV_FILE"

: "${CLANG_BIN:?请设置 CLANG_BIN（与手机 /proc/version 完全一致的 AOSP Clang bin 目录）}"
: "${GKI_SRC:?请设置 GKI_SRC（与手机内核版本一致的 GKI 内核源码目录）}"
: "${KBUILD_OUT:?请设置 KBUILD_OUT（已完成 modules_prepare 的 Kbuild 输出目录）}"
: "${WLAN_SRC:?请设置 WLAN_SRC（已打好补丁的 qcacld-3.0 目录）}"
: "${VENDOR_INC:?请设置 VENDOR_INC（高通/厂商头文件目录，含 soc/qcom/*.h 与 cnss*.h）}"
: "${SYMVERS:?请设置 SYMVERS（airdrop-kit extract-symvers 生成的权威 Module.symvers）}"
: "${OUT_KO_DIR:?请设置 OUT_KO_DIR（输出目录）}"

abs_dir() { (cd "$1" && pwd); }

mkdir -p "$OUT_KO_DIR"
CLANG_BIN=$(abs_dir "$CLANG_BIN")
GKI_SRC=$(abs_dir "$GKI_SRC")
KBUILD_OUT=$(abs_dir "$KBUILD_OUT")
WLAN_SRC=$(abs_dir "$WLAN_SRC")
VENDOR_INC=$(abs_dir "$VENDOR_INC")
OUT_KO_DIR=$(abs_dir "$OUT_KO_DIR")
WONDER_SRC=$(abs_dir "${WONDER_SRC:-$REPO_ROOT/kernel/wonder}")
if [ -n "${DATAIPA_SRC:-}" ]; then
    DATAIPA_SRC=$(abs_dir "$DATAIPA_SRC")
fi

export PATH="$CLANG_BIN:$PATH"
JOBS=${JOBS:-$(nproc)}

cp -f "$SYMVERS" "$KBUILD_OUT/Module.symvers"

COMMON_KCFLAGS="-DCONFIG_CFG80211_MODULE=1 -DCONFIG_MAC80211_MODULE=1 -DCONFIG_NL80211_TESTMODE=1 -DCONFIG_CFG80211_DEBUGFS=1"
COMMON_MAKE_ARGS=(
    -C "$GKI_SRC" "O=$KBUILD_OUT"
    ARCH=arm64 LLVM=1 LLVM_IAS=1 LOCALVERSION=""
    KBUILD_MODPOST_WARN=0
    -j"$JOBS"
)

# 1. 编译 wonder.ko（注意开启 CONFIG_NL80211_TESTMODE=1 与 CONFIG_CFG80211_DEBUGFS=1 对齐原厂 cfg80211/mac80211）
echo "=== [1/3] 编译 wonder.ko ==="
make "${COMMON_MAKE_ARGS[@]}" M="$WONDER_SRC" \
    KCFLAGS="$COMMON_KCFLAGS -I$WONDER_SRC/include -I$VENDOR_INC" \
    modules

# 2. 编译 qcacld-3.0（传入 CHIP_NAME、WLAN_CTRL_NAME 与 QCA_WIFI_FTM_NL80211 对齐原厂 ABI）
echo "=== [2/3] 编译 ${WLAN_MODNAME}.ko ==="
EXTRA_IPA_INC=""
if [ -n "${DATAIPA_SRC:-}" ]; then
    EXTRA_IPA_INC="-I$DATAIPA_SRC/drivers/platform/msm/include -I$DATAIPA_SRC/drivers/platform/msm/include/uapi"
fi
make "${COMMON_MAKE_ARGS[@]}" M="$WLAN_SRC" \
    WLAN_ROOT="$WLAN_SRC" \
    MODNAME="$WLAN_MODNAME" CHIP_NAME="$WLAN_CHIP_NAME" WLAN_CTRL_NAME="${WLAN_CTRL_NAME:-wlan}" \
    CONFIG_QCA_CLD_WLAN_PROFILE="$WLAN_DEFCONFIG" \
    CONFIG_QCA_CLD_WLAN=m CONFIG_NL80211_TESTMODE=y QCA_WIFI_FTM_NL80211=y \
    KCFLAGS="$COMMON_KCFLAGS -DCONFIG_IPA3_MODULE=1 -DCONFIG_CNSS2_MODULE=1 -DCONFIG_QCOM_QMI_HELPERS_MODULE=1 -DCONFIG_QCOM_RPROC_COMMON_MODULE=1 -DCONFIG_QCOM_VA_MINIDUMP_MODULE=1 -DCONFIG_QCOM_IOMMU_UTIL_MODULE=1 -DCONFIG_SCHED_WALT_MODULE=1 -DCONFIG_ARM_SMMU_MODULE=1 -Wno-error -I$VENDOR_INC -I$VENDOR_INC/uapi $EXTRA_IPA_INC" \
    modules

# 3. 剥离调试段输出到 OUT_KO_DIR，并编译 libxos_novintf.so
echo "=== [3/3] 剥离调试符号并编译 libxos_novintf.so ==="
llvm-strip --strip-debug -o "$OUT_KO_DIR/wonder.ko" "$WONDER_SRC/wonder.ko"
llvm-strip --strip-debug -o "$OUT_KO_DIR/${WLAN_MODNAME}.ko" "$WLAN_SRC/${WLAN_MODNAME}.ko"
make -C "$REPO_ROOT/src/libxos_novintf" CC="$CLANG_BIN/clang" OUT="$OUT_KO_DIR/libxos_novintf.so" all

echo "构建完成："
ls -lh "$OUT_KO_DIR/wonder.ko" "$OUT_KO_DIR/${WLAN_MODNAME}.ko" "$OUT_KO_DIR/libxos_novintf.so"
echo "下一步请务必运行 airdrop-kit audit-abi 核对全部 ABI/CRC/KCFI 偏移后再上机。"
