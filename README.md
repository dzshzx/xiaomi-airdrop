# xiaomi-airdrop

面向小米高通机型的原生 Apple AirDrop（AWDL）互通方案（**方案 B：保留原厂 Wi-Fi 固件、不刷写分区**），包含完整技术原理、通用防变砖 KernelSU 模块模板、内核补丁与面向其他小米机型的实验性自主移植工具链。

> [!IMPORTANT]
> **仅含开源代码与工具，不含闭源二进制**：本仓库不分发小米、高通或苹果的闭源固件与系统组件（如 `amss20.bin`、`DomesticXOsComm`、`libxos.so` 等）。打包可刷入的 KernelSU 模块时，需在本地自行编译驱动并提供自有合规固件中的用户态组件。

## 实机验证状态

| 机型 | 代号 | SoC / 无线芯片 | 验证系统 / 内核 | 状态 |
| :--- | :--- | :--- | :--- | :--- |
| **小米 17** | `pudding` | SM8850 (`canoe`) / WCN7851 (`peach_v2`) | HyperOS `OS4.0.6.0.XPCCNXM` / `6.12.69-android16-6-*` | **已实机跑通双向 AirDrop 文件传输、开机自启与自动退避** |
| 其他小米高通机型 | 见 [移植指南](docs/porting-guide.md) | SM8850 / SM8750 / SM8650 等 (`qcacld-3.0`) | HyperOS（含内置 AirDrop 逻辑的小米互传） | **实验性自主移植** |

## 核心特点

- **方案 B（零固件替换、零刷分区）**：完全保留手机原厂 `amss20.bin` Wi-Fi 固件，不借用其他厂商固件，不修改 `boot`/`vendor`/`vendor_dlkm` 分区。通过移植 [Weverses/OPAirDrop](https://github.com/Weverses/OPAirDrop) 的 NDI 后端 PAS/WonderTap 补丁与适配小米设备树的 Wonder 虚拟 Soft-MAC 驱动，在原厂固件上实现 AWDL 空中收发。
- **6 层防不开机与自动退避保护**：
  - 无 `post-fs-data.sh`、无启动期 `sepolicy.rule`、无分区覆盖挂载，绝不阻塞开机；
  - 仅在 `sys.boot_completed=1` 且原厂 Wi-Fi 稳定后再异步热切换；
  - OTA 升级换内核自动停用退避；
  - 换驱动前经 `fsync` 原子落盘保护标记，加载后观察 15 秒稳定性才清除；异常重启 **1 次立即熔断停用**，普通失败当场热回滚原厂 Wi-Fi（连续 2 次停用）；
  - KernelSU 管理器点「执行」即可不重启热切换回原厂或恢复开启。
- **零依赖 Go 移植工具链 (`airdrop-kit`)**：
  - `extract-symvers`：直接从手机原厂 `boot.img`（`PREL32 __ksymtab/__kcrctab`）与 `vendor_dlkm`/`system_dlkm` 提取权威 `Module.symvers` 并交叉核对零失配。
  - `audit-abi`：纯 Go 静态 ELF 校验器，上机前自动核对 `vermagic`、`struct module` 卸载入口偏移（防 `[permanent]`）、`SP_EL0` 栈金丝雀偏移（防随机 panic）、`cfg80211_ops`/`ieee80211_ops` 回调布局、INI 路径、`/dev/wlan`、符号 CRC 与 KCFI 类型哈希。
  - `pack-module`：读取 `devices/<代号>.env` 渲染通用模板，校验所有 AArch64 ELF 载荷并输出 KernelSU `.zip` 模块包。

## 目录结构

```text
├── cmd/airdrop-kit/      # 零依赖 Go CLI（extract-symvers / audit-abi / pack-module）
├── kernel/wonder/        # 适配小米设备树与 libxos.so 的 Wonder 驱动源码（GPL-2.0）
├── patches/              # 面向小米开源 qcacld-3.0 的 NDI-PAS / WonderTap 补丁
├── src/libxos_novintf/   # 跳过 VINTF 声明检查的轻量 LD_PRELOAD 垫片源码
├── module-template/      # 按 device.env 参数化的防变砖 KernelSU 模块模板
├── devices/              # 机型配置（已验证的 pudding.env 与通用 template.env）
├── tools/                # 手机端兼容性探测/素材导出脚本与通用驱动构建脚本
└── docs/                 # 架构原理与跨机型自主移植指南
```

## 快速开始

1. **构建 `airdrop-kit` 工具**：
   ```bash
   go build -o airdrop-kit ./cmd/airdrop-kit
   ```
2. **阅读原理解析**：见 [docs/architecture.md](docs/architecture.md)（完整调用链、方案 B 原理、8 个 GKI/HyperOS ABI 关键坑与 6 层防变砖状态机）。
3. **适配小米 17 或移植其他小米高通机型**：见 [docs/porting-guide.md](docs/porting-guide.md)（从 `tools/probe-device.sh` 探测开始到 `audit-abi` 与 `pack-module` 打包的全流程）。

## 已知边界与使用说明

- **向 iPhone / iPad 发送文件时，苹果端需开启「所有人 10 分钟」**：这是苹果 AirDrop 协议限制（「仅限联系人」需要由苹果官方 CA 签发并绑定 Apple ID 的客户端 TLS 身份证书，所有非苹果设备均无法绕过）；发给 Mac 可在 macOS 上保持「所有人」。
- **传输期间短暂断开 5 GHz Wi-Fi**：进入「小米互传 → 与 Apple 设备互传」时，AWDL 使用 5 GHz 信道 149（5745 MHz），退出页面后普通 Wi-Fi 会自动回连。

## 许可与致谢

- 工具、脚本、模块模板与文档采用 **GNU GPL v3.0**（见 [LICENSE](LICENSE)）；内核驱动与补丁遵循 **GNU GPL v2.0**（见 [LICENSES/GPL-2.0-only.txt](LICENSES/GPL-2.0-only.txt)）及原文件 SPDX 声明。
- 详细上游致谢与第三方声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
