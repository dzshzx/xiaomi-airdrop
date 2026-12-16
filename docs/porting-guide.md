# 实验性跨机型自主移植指南

本指南面向希望将方案 B（保留原厂 Wi-Fi 固件）移植到**其他已 Root 的小米高通机型**的开发者。

> [!WARNING]
> 除已实机验证的小米 17（`pudding`）外，其他机型均属于**实验性自主移植**。不同代高通芯片的 `qcacld-3.0` 代码基线、内核版本和原厂设备树存在差异，上机前**必须**跑通 `airdrop-kit audit-abi` 全项校验，并确保手机已解锁且具备 KernelSU 安全模式恢复手段。

## 1. 目标机型可行性门槛

满足以下条件的小米高通机型移植成功率最高：

1. **高通 `qcacld-3.0` Wi-Fi 驱动**：`lsmod` 中存在 `qca_cld3_*`（例如 SM8850 `qca_cld3_peach_v2`、SM8750 `qca_cld3_peach_v2` / `qca_cld3_kiwi_v2`、SM8650 `qca_cld3_kiwi_v2`）。
2. **有对应平台的开源内核与 WLAN 驱动源码**：可在 `MiCode/Xiaomi_Kernel_OpenSource` 找到同代高通 SoC 的 `qcacld-3.0`（或高通开源同基线代码）。
3. **HyperOS 小米互传内置 AirDrop 逻辑**：`com.miui.mishare.connectivity` 5.5+（可用下方探测脚本一键确认是否内置 `/proc/sys/net/wonder/wonder_enable` 与 `IDomesticXOsComm` 检查）。
4. **原厂 `mac80211.ko` 与 `cnss2.ko`**：
   - 若设备树已带 `/sys/bus/platform/devices/*wonder*` 节点（且原厂 `cnss2.ko` 导出 `wonder_comp_ops`），可直接复用原厂 `cnss2.ko` 与本仓 `kernel/wonder/`。
   - 若老机型设备树无 `wonder` 节点，可参考 `Weverses/OPAirDrop` 额外编译一个轻量 platform provider 模块，或修改 `kernel/wonder/main.c` 直接按平台设备绑定。

## 2. 第一步：在目标手机上跑兼容性探测与素材采集

把 [tools/probe-device.sh](../tools/probe-device.sh) 推到目标手机并执行：

```bash
adb push tools/probe-device.sh /data/local/tmp/
# 1. 先只读探测，检查是否满足门槛，并获取建议的 devices/<codename>.env 草稿
adb shell su -c "sh /data/local/tmp/probe-device.sh"

# 2. 确认可行后，一键导出编译与 ABI 核对所需的原厂素材
adb shell su -c "DUMP=1 sh /data/local/tmp/probe-device.sh"
adb pull /data/local/tmp/airdrop-dump-<codename> ./device-dump/
```

根据探测输出，复制 [devices/template.env](../devices/template.env) 为 `devices/<codename>.env` 并填入实际字段（参考已验证的 [devices/pudding.env](../devices/pudding.env)）。

## 3. 第二步：从原厂 `boot.img` 与 `.ko` 提取权威 `Module.symvers`

GKI 内核开启了 `CONFIG_MODVERSIONS`，自编译 `.ko` 只要有任意一个导入符号 CRC 不一致就会被内核拒绝加载。直接用本仓零依赖 Go 工具从手机原厂 `boot.img` 和原厂 `.ko` 提取完整 `Module.symvers`：

```bash
go build -o airdrop-kit ./cmd/airdrop-kit

./airdrop-kit extract-symvers \
  --boot ./device-dump/boot.img \
  --modules-dir ./device-dump/vendor_dlkm_modules \
  --modules-dir ./device-dump/system_dlkm_modules \
  --out ./device-dump/Module.symvers
```

工具会自动扫描 ARM64 内核镜像里的 `PREL32 __ksymtab` / `__kcrctab`，并与全部原厂 `.ko` 的导入 CRC 做交叉验证；若出现任意失配会直接报错中止。

## 4. 第三步：准备完全一致的 AOSP Clang 与 GKI 内核构建树

1. **查看精确编译器版本**：看 `probe-device.sh` 打印的 `/proc/version`（例如 `Android (..., based on r536225) clang version 19.0.1`），从 AOSP `prebuilts/clang/host/linux-x86` 下载**同主次版本号与同 LLVM revision** 的 Clang（确保 KCFI 类型哈希 100% 一致）。
2. **准备同版本 GKI 内核源码**：按 `uname -r`（如 `6.12.69-android16-6-*` 或 `6.6.x-android15-*`）拉取对应 AOSP GKI `common` 源码分支。
3. **基于手机原厂 `kernel.config` 执行 `modules_prepare`**：
   - 将 `./device-dump/kernel.config` 拷入 `kbuild/.config`。
   - **关键检查**：确保以下选项在 `olddefconfig` 后保持开启（缺一不可，否则会产生 `[permanent]` 或栈金丝雀偏移错误）：
     - `CONFIG_DEBUG_INFO_BTF=y`
     - `CONFIG_DEBUG_INFO_BTF_MODULES=y`
     - `CONFIG_SCHED_CLASS_EXT=y`（若原厂 `kernel.config` 开启了该项）
     - `CONFIG_EXT_GROUP_SCHED=y`（若原厂 `kernel.config` 开启了该项）
   - 若目标内核 `vermagic` 为 `6.12.69-android16-6-4k`，请确认 `kbuild/include/config/kernel.release` 与原厂 `modinfo` 的 `vermagic` 首段**逐字符一致**（可通过 `.scmversion` 和 `LOCALVERSION` 消除多余的 `+` 后缀）。
   - 执行 `make ARCH=arm64 LLVM=1 LLVM_IAS=1 olddefconfig modules_prepare`。

## 5. 第四步：拉取目标机型 `qcacld-3.0` 并移植补丁

1. 从 `MiCode/Xiaomi_Kernel_OpenSource` 获取对应 SoC 的 `qcacld-3.0` 与厂商头文件（`dataipa`、`soc/qcom/*.h`、`cnss2.h` 等）。
2. 在 `wlan-songyuan` 根目录（同时包含 `qcacld-3.0/` 与 `qca-wifi-host-cmn/`）尝试应用 SM8850 参考补丁：
   ```bash
   git -C /path/to/wlan-songyuan apply --check /path/to/xiaomi-airdrop/patches/qcacld-3.0-sm8850.patch
   ```
   - **同代 SM8850 机型**：通常可直接 `git apply` 干净合入。
   - **跨代机型（如 SM8750 / SM8650）**：`opairshare` 独立头文件（`wma_opairshare_*.h`、`wlan_hdd_opairshare_*.h`、`dp_opairshare_rx_audit.h`、`wlan_policy_mgr_opairshare_sta_coexist.h`）可直接复制到源码目录，其余少量挂接点（`wlan_hdd_wondertap.c`、`wlan_hdd_tx_rx.c`、`wlan_hdd_wmm.c`、`target_if_vdev_mgr_tx_ops.c`、`wma_data.c`、`dp_tx.c`、`dp_rx_mon_dest_1.0.c`）按 `patches/qcacld-3.0-sm8850.patch` 中的上下文手工对齐即可。
   - **移植必核对项**：
     - `wlan_hdd_tx_rx.c` / `wlan_hdd_wmm.c` 中对 `real_num_tx_queues == 1` 的单队列保护；
     - 5 GHz 信道使用 `WMI_HOST_MODE_11NA_HT20` 与 `cfreq1`/`ch_width` 对齐；
     - `Kbuild` 中是否已包含 `wlan_hdd_wondertap.o`。

## 6. 第五步：编译并执行上机前全量 ABI 核对（必做）

调用通用构建脚本：

```bash
CLANG_BIN=/path/to/clang/bin \
GKI_SRC=/path/to/gki-src \
KBUILD_OUT=/path/to/kbuild-out \
WLAN_SRC=/path/to/patched-qcacld-3.0 \
VENDOR_INC=/path/to/vendor-include \
DATAIPA_SRC=/path/to/dataipa \
SYMVERS=./device-dump/Module.symvers \
OUT_KO_DIR=./out/<codename>/ko \
bash tools/build-ko.sh devices/<codename>.env
```

**上机前强制运行 `airdrop-kit audit-abi`：**

```bash
./airdrop-kit audit-abi \
  --stock-wlan ./device-dump/vendor_dlkm_modules/<WLAN_MODNAME>.ko \
  --built-wlan ./out/<codename>/ko/<WLAN_MODNAME>.ko \
  --built-wonder ./out/<codename>/ko/wonder.ko \
  --symvers ./device-dump/Module.symvers \
  --chip-name <WLAN_CHIP_NAME>
```

只有当输出 **`ABI_AUDIT_PASS`**（`vermagic`、`this_module`、`sp_el0`、`wlan_hdd_cfg80211_ops`、`wonder_mac80211_ops`（`ieee80211_ops`）、`INI & /dev/wlan`、`CRC`、`KCFI` 全部 `OK`）后，才允许打包上机！

> [!TIP]
> 若某款机型的原厂 `cfg80211.ko` / `mac80211.ko` 开启了不同的 `CONFIG_*`（例如 `CONFIG_CFG80211_WEXT=y` 或 `CONFIG_MAC80211_DEBUGFS=y`），`audit-abi` 会精确打印 `wlan_hdd_cfg80211_ops` 中首个错位偏移，对照内核头文件增删对应 `-DCONFIG_*` 宏即可迅速对齐。

## 7. 第六步：准备用户态组件并打包防变砖 KernelSU 模块

将你从自有合规 HyperOS 固件（含原生 AirDrop 支持的固件，如小米 18 Pro 系列）提取的 4 个用户态文件与刚才编出的 `libxos_novintf.so` 放入 `./local-inputs/xos/`：

```text
local-inputs/xos/
├── bin/DomesticXOsComm
└── lib64/
    ├── com.domestic.xoscomm-V1-ndk.so
    ├── libev.so
    ├── libxos.so
    └── libxos_novintf.so
```

然后用 `airdrop-kit pack-module` 读取 `devices/<codename>.env` 渲染通用模板，校验全部 AArch64 ELF 载荷与内核 `vermagic` 并输出该机型专属的防变砖 KernelSU `.zip` 模块包：

```bash
./airdrop-kit pack-module \
  --device devices/<codename>.env \
  --template module-template \
  --ko-dir ./out/<codename>/ko \
  --xos-dir ./local-inputs/xos \
  --out ./dist/xiaomi_airdrop_<codename>-v1.0.0.zip
```

## 8. 第七步：分阶段安全验收建议

首次在新机型上验证时，建议按以下顺序进行，风险最低：

1. **先用 KernelSU 安装模块但保持手机连接电脑（确保有 `adb` 或移动数据通道）**，或直接先手动跑 `load-stack.sh` 观察实时 `dmesg`。
2. **确认普通 Wi-Fi 正常且模块非 `[permanent]`**：检查 `/proc/modules` 中无 `[permanent]`、`/dev/wlan` 存在、普通 Wi-Fi 可正常联网。
3. **确认小米互传识别**：检查 `logcat` 出现 `isWonderEnabled: wonderEnable=1` 与 `XOS service bound successfully`，并在「设置 → 更多连接 → 小米互传」看到「与 Apple 设备互传」。
4. **确认空中收发**：进入「与 Apple 设备互传」页面后，观察 `ip link` 出现 `wonder0` / `wondertap0` / `opairsharerx0` / `xos0`，并与苹果设备实测双向文件传输。
5. **验收热恢复与开机自启**：在 KernelSU 点两次「执行」确认热暂停/热恢复均正常，再重启一次核对 `/data/adb/<MODULE_ID>/boot.log` 通过 15 秒稳定性观察。

## 常见问题排查

- **`wonder.ko` 绑定失败（未看到 `Connected to wlan ver`）**：先确认 `probe-device.sh` 是否检测到 `/sys/bus/platform/devices/*wonder*` 节点；若无该节点，说明该机型设备树未声明 `qcom,cnss-vendor-wlan-wonder`，需要额外的 DT/platform provider。
- **打开「与 Apple 设备互传」报 `Vendor init failed: -95`**：说明 `WCNSS_qcom_cfg.ini` 中 `monitor_mode_concurrency=1` 未生效，检查 `STOCK_INI` 路径是否与 `dmesg` 中 `ueventd` 加载的路径完全一致。
- **小米互传报 `Service not found` 且 `dmesg` 有 `avc: denied { find }`**：查看 `avc` 中的 `scontext`（如 `platform_app_35` / `platform_app_37`），将其加入 `module-template/scripts/common.sh` 的 `app_doms`（若小米互传当时未运行，动态探测不会提前扫到它）。
