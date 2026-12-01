#!/system/bin/sh
# late_start service 入口：绝不阻塞开机流程，立即脱离终端异步拉起 boot-worker.sh
unset ASH_STANDALONE
export PATH="/data/adb/ksu/bin:/data/adb/magisk:/system/bin:/vendor/bin:$PATH"

MODDIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
[ -x "$MODDIR/scripts/boot-worker.sh" ] || exit 0

detach=nohup
command -v setsid >/dev/null 2>&1 && detach=setsid
"$detach" /system/bin/sh "$MODDIR/scripts/boot-worker.sh" </dev/null >/dev/null 2>&1 &
exit 0
