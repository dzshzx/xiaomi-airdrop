# 技术原理与防变砖设计

本文说明 HyperOS 原生 AirDrop 的完整调用链、保留原厂 Wi-Fi 固件（方案 B）的关键机制、在 Android 16 / GKI 6.12 上必须对齐的 8 个 ABI 与运行时细节，以及 KernelSU 模块的 6 层防不开机退避机制。

## 1. HyperOS 原生 AirDrop 调用链

较新版本的小米互传（`com.miui.mishare.connectivity` 5.5+）已经内置了与苹果 AirDrop 互通的应用层协议栈（BLE 发现、AWDL 调度、mDNS `_airdrop._tcp.local`、HTTPS/TLS 传输），它在启动时只检查两个系统能力：

1. `/proc/sys/net/wonder/wonder_enable` 是否存在且值为 `1`；
2. AIDL 服务 `com.domestic.xoscomm.IDomesticXOsComm/default` 是否可绑定。

完整数据与控制链路如下：

```mermaid
flowchart TD
    A["小米互传 MiShare (platform_app_36)"] -->|"读取 /proc/sys/net/wonder/wonder_enable = 1"| B["wonder.ko sysctl"]
    A -->|"Binder IPC: IDomesticXOsComm/default"| C["DomesticXOsComm + libxos.so (+ libxos_novintf.so)"]
    C -->|"nl80211 / 厂商命令 SET_FEATURES & SET_STATION_INFO"| D["wonder.ko (虚拟 Soft-MAC, Wiphy wonder)"]
    C -->|"创建虚拟网卡 xos0 (IPv6 Link-Local)"| A
    D -->|"component_master 绑定 cnss2 wonder_comp_ops"| E["qca_cld3_*.ko (NDI-PAS 后端 + wondertap0)"]
    E -->|"passthru_fwtype=7 (NDI VDEV) + WMI 原始发送"| F["原厂高通 Wi-Fi 固件 amss20.bin (不动)"]
    E -->|"opairsharerx0 辅助监听 (monitor_mode_concurrency=1)"| F
```

## 2. 为什么“方案 B”不需要替换 Wi-Fi 固件？

原生支持 AirDrop 的机型（如小米 18 Pro 或部分一加机型）在 Wi-Fi 固件内部开放了专用的直通（PAS/WonderTap）VDEV 类型。对于尚未获得官方固件更新的小米 17 等机型，强行替换其他机型/厂商的 `amss20.bin` 存在校验、射频校准与稳定性风险。

**方案 B** 借鉴了 [Weverses/OPAirDrop](https://github.com/Weverses/OPAirDrop) 的 NDI 后端 PAS/WonderTap 补丁思路，**完全保留原厂 `amss20.bin` 固件不动、不修改 `boot`/`vendor`/`vendor_dlkm` 分区**，仅通过开源内核驱动补丁与适配小米设备树的 Wonder 虚拟 Soft-MAC 驱动实现 AWDL 空中收发：

1. **NDI 后端映射（`passthru_fwtype=7`）**：向原厂高通固件申请标准 NAN Data Interface（NDI）VDEV，并在信道 149（5745 MHz，5 GHz `WMI_HOST_MODE_11NA_HT20`）启动；宿主侧维护仅主机态的 VDEV 状态转换（`passthru_ndi_no_up=1`），避免固件拒绝非标准控制指令。
2. **WMI 原始帧发送与单队列适配**：AWDL 同步帧（PSF/MIF Action 帧）与数据帧经 `wondertap0` 注入，走 WMI 原始发送桥接与 DP 数据通路发出；同时对单发送队列（`real_num_tx_queues == 1`）做边界保护，防止高通多队列 WMM 索引越界。
3. **辅助监听接收（`opairsharerx0`）**：利用高通驱动自带的 STA + Monitor 并发能力（通过运行时临时挂载 `WCNSS_qcom_cfg.ini` 开启 `monitor_mode_concurrency=1`），将空中收到的苹果设备 AWDL 帧经 radiotap 封装递交给 `wonder.ko` 再交由 `libxos.so` 解析。
4. **复用原厂 `cnss2.ko` 与 `mac80211.ko`**：小米 17 的原厂设备树中已存在 `/soc/qcom,cnss-vendor-wlan-wonder` 节点且原厂 `cnss2.ko` 已带 `wonder_comp_ops`，因此自编译的 `wonder.ko` 可直接完成 component 绑定，无需替换 `cnss2.ko` 或 `mac80211.ko`。

## 3. GKI 6.12 / HyperOS 实机趟出的 8 个关键 ABI 与运行时细节

在 GKI 开启 `MODVERSIONS`、`CFI_CLANG`（KCFI）、`STACKPROTECTOR_STRONG` 与严格 SELinux 的真机环境下，单靠“编出 `.ko` 且 `vermagic` 相同”远远不够。以下 8 项与导出/导入符号 CRC、KCFI 类型哈希均在真机实测中被直接命中，并已固化进零依赖 Go 静态 ELF 校验器 `airdrop-kit audit-abi` 和构建脚本：

| # | 症状 | 根因 | 解决与核对方式 |
| :--- | :--- | :--- | :--- |
| 1 | 模块加载后变成 `[permanent]` 无法 `rmmod` | 编译配置漏开 `CONFIG_DEBUG_INFO_BTF_MODULES=y`，导致 `struct module` 中 `exit` 指针偏移少 24 字节（`0x5e0` vs 原厂 `0x5f8`），内核读到 `NULL` | 在 Kbuild `.config` 开启 `CONFIG_DEBUG_INFO_BTF=y` 与 `CONFIG_DEBUG_INFO_BTF_MODULES=y`；`audit-abi` 逐字节比对 `.rela.gnu.linkonce.this_module` |
| 2 | 潜在随机 `__stack_chk_fail` 内核崩溃 | 编译配置漏开 `CONFIG_SCHED_CLASS_EXT=y` / `CONFIG_EXT_GROUP_SCHED=y`，导致 `task_struct.stack_canary` 偏移差 192 字节（`0x650` vs 原厂 `0x710`） | 与手机 `/proc/config.gz` 对齐开启 `SCHED_CLASS_EXT`；`audit-abi` 直接解码 `.text` 中 `mrs xN, SP_EL0; ldr xM, [xN, #imm]` 核对偏移 |
| 3 | `ieee80211_alloc_hw_nm` 与 `wiphy_new_nm` 报 `WARN_ON` 失败 | 原厂 `cfg80211.ko` / `mac80211.ko` 编译时开启了 `CONFIG_NL80211_TESTMODE=y` 与 `CONFIG_CFG80211_DEBUGFS=y`，未定义时回调表整体前移 16 字节 | 传入 `-DCONFIG_NL80211_TESTMODE=1 -DCONFIG_CFG80211_DEBUGFS=1` 及 `QCA_WIFI_FTM_NL80211=y`；`audit-abi` 核对 `wlan_hdd_cfg80211_ops` 与 `wonder_mac80211_ops`（`ieee80211_ops`）回调布局（0 差异） |
| 4 | 找不到 `WCNSS_qcom_cfg.ini` | 未传 `CHIP_NAME=peach_v2`，驱动拼接出 `qca_cld3_peach_v2/WCNSS_qcom_cfg.ini` | 传 `CHIP_NAME=<chip>`；`audit-abi` 检查 `.ko` 内嵌 INI 路径 |
| 5 | `android.hardware.wifi-service` 无法打开 Wi-Fi | 未传 `WLAN_CTRL_NAME=wlan`，驱动未创建 `/dev/wlan` 控制字符设备 | 传 `WLAN_CTRL_NAME=wlan`；`audit-abi` 检查 `wlan_hdd_state_fops` 符号 |
| 6 | `DomesticXOsComm` 注册服务报 `VINTF declaration error` | `com.domestic.xoscomm-V1-ndk.so` 调用了 `AIBinder_markVintfStability`，而原厂 `/vendor/etc/vintf/manifest` 未声明该 HAL | 用 3 行 `libxos_novintf.so` 通过 `LD_PRELOAD` 将 `AIBinder_markVintfStability` 置空，使其以默认 SYSTEM 稳定性注册，免改 `/vendor` |
| 7 | 小米互传绑定服务被 SELinux 拦截 | Android 16 上小米互传运行在版本化域 `platform_app_36` 而非 `platform_app` | 运行时经 `ksud sepolicy patch` 同时放行 `platform_app_36` 与 `/system/bin/ps -AZ` 动态探测到的实际域；启动时 `unset ASH_STANDALONE` 避免 BusyBox 覆盖 toybox |
| 8 | 打开“与 Apple 设备互传”时报 `-EOPNOTSUPP (-95)` | 原厂 `WCNSS_qcom_cfg.ini` 未开启 `monitor_mode_concurrency=1`，辅助监听被拒绝 | 加载驱动前通过 `/dev` 内存副本 `mount -o bind` 临时注入 `monitor_mode_concurrency=1`，卸载或重启即还原 |

## 4. 6 层防不开机与自动退避机制

KernelSU 模块（`module-template/`）面向日常开机自启设计，把“绝不导致手机不开机”放在最高优先级：

1. **零启动期阻塞与开机后异步切换**：不包含 `post-fs-data.sh`、不包含启动期 `sepolicy.rule`、不挂载 `/system` 或 `/vendor` 覆盖目录；`service.sh` 仅脱离终端拉起 `boot-worker.sh` 并在毫秒级返回，由后者等到 `sys.boot_completed=1` 且原厂 Wi-Fi（`/dev/wlan`）稳定后再异步执行热切换。
2. **启动检查前置（OTA 自动退避）**：`boot-worker.sh` 首先校验 `ro.product.device` 与 `uname -r` 通配符；一旦系统 OTA 升级更换了内核，模块立刻自动创建 `disable` 停用自己并保留原厂 Wi-Fi，不尝试加载旧驱动。
3. **1 次异常重启熔断 + 2 次连续失败熔断**：
   - 切换驱动前，通过 `write_atomic`（临时文件 + `fsync` + `mv` + 目录 `fsync`）写入 `pending_boot_id`（当前 `boot_id`）和递增后的 `fail_count`。
   - 若加载期间或随后的稳定性观察期内发生内核崩溃/硬重启，下次开机检测到残留的旧 `pending_boot_id`（或损坏空文件），**1 次即熔断停用**（写入 `disable` 与原因到 `module.prop`）。
   - 若发生普通软失败，当场热回滚原厂 Wi-Fi，连续 2 次同样自动熔断停用。
4. **事务式热回滚**：`load-stack.sh` 在临界区内屏蔽中断二次打断（`on_exit` 中 `set +e; trap '' INT TERM`）并精确跟踪 `HAL_RUNNING` 状态，任一步失败自动停 HAL、卸载测试模块、解除临时 INI 挂载、重装原厂驱动并恢复原 Wi-Fi 开关状态。
5. **15 秒加载后稳定性观察窗口**：加载成功并不立刻清零保护标记，而是持续等待 15 秒并复核 `wonder`、`/dev/wlan` 与 `IDomesticXOsComm/default` 全部在线后，才清除 `pending_boot_id` 与 `fail_count`。
6. **无重启一键控制**：通过 `/dev/airdrop.lock` 互斥锁防止并发冲突，在 KernelSU 管理器点击「执行」（`action.sh`）即可热暂停回原厂或热恢复开启；且仅在加载彻底成功后才清除 `disable` 与退避状态。

## 5. 为什么苹果端仍需开启「所有人 10 分钟」？

苹果在 iOS 16.2+ 中强制「仅限联系人」模式在建立 AWDL/TLS 通道后校验双向客户端证书，发送方必须提供由 Apple 官方 CA 签发、绑定 Apple ID 的身份证书与私钥。包括官方支持 AirDrop 互通的 Pixel、小米 18 Pro 在内，所有非苹果设备均无法伪造苹果官方 CA 签名，因此给 iPhone/iPad 发送文件时苹果端需切到「所有人 10 分钟」；给 Mac 发送则可在 macOS 上保持「所有人」。
