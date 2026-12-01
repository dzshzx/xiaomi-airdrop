# 第三方组件与许可声明

本项目基于以下开源项目与公开内核源码进行适配，遵循各上游协议保留原始版权与许可声明。

## 1. Weverses/OPAirDrop（OPAirShare）
- **用途**：NDI-backed PAS/WonderTap 内核补丁设计参考（`patches/qcacld-3.0-sm8850.patch` 中的 `opairshare` 头文件与数据通路适配），以及 Google Wonder 虚拟 Soft-MAC 驱动适配基础。
- **许可**：用户态/脚本/文档部分为 `GPL-3.0-only`（见根目录 [LICENSE](LICENSE)）；内核适配代码为 `GPL-2.0-only`（见 [LICENSES/GPL-2.0-only.txt](LICENSES/GPL-2.0-only.txt)）。

## 2. Google Wonder WiFi Virtual Soft-MAC Driver
- **位置**：`kernel/wonder/`
- **许可**：`GPL-2.0-only`（见 [LICENSES/GPL-2.0-only.txt](LICENSES/GPL-2.0-only.txt)）。
- **本仓修改**：新增小米设备树 `compatible` 节点匹配（`qcom,cnss-vendor-wlan-wonder`）、`/proc/sys/net/wonder/wonder_enable` 控制项、`libxos.so` 所需的厂商命令（`SET_STATION_INFO` / `SET_FEATURES`）与设备树节点引用计数修复。

## 3. Qualcomm `qcacld-3.0` / `MiCode/Xiaomi_Kernel_OpenSource`
- **用途**：`patches/qcacld-3.0-sm8850.patch` 面向小米 SM8850 开源 Wi-Fi 驱动（`wlan-songyuan/qcacld-3.0`）的增量补丁。
- **许可**：遵循原文件所附 ISC / GPLv2 许可声明。

## 4. 闭源与商标声明
- 本仓库**不包含**任何小米、高通或苹果的闭源二进制文件、Wi-Fi 固件（`amss20.bin` 等）或提取的系统服务二进制（`DomesticXOsComm`、`libxos.so` 等）。
- 用户在自行打包 KernelSU 模块时，需在本地从自有合规固件中提供对应用户态组件。
- Xiaomi、HyperOS、Apple、AirDrop、Qualcomm 及其相关商标归各自权利人所有。本项目为社区独立研究与实验性工具，与上述厂商无任何官方关联或背书。
