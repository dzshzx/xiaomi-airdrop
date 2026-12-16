# xiaomi-airdrop

面向小米高通机型的原生 Apple AirDrop 互通方案（方案 B：保留原厂 Wi-Fi 固件、不刷分区）。

> **不含闭源组件**：本仓仅含开源代码与工具，不分发小米/高通/苹果固件或 `DomesticXOsComm`/`libxos.so` 等二进制。

## 实机验证状态

| 机型 | 平台 | 系统 / 内核基线 | 状态 |
| :--- | :--- | :--- | :--- |
| 小米 17 (`pudding`) | SM8850/WCN7851 | OS4.0.6.0.XPCCNXM/6.12.69 | 已通双向/自启/退避 |
| 其他高通机型 | SM8850/8750/8650 | HyperOS 互传 5.5+ | [实验性移植](docs/porting-guide.md) |

## 核心特点

- **方案 B 零刷写**：保留原厂固件与分区，借 NDI-PAS 补丁与 Wonder 驱动互通。
- **防变砖与热切换**：6 层保护不阻塞开机，异常自动熔断回滚原厂，KernelSU 一键热切。
- **零依赖 Go 工具链**：`airdrop-kit` 覆盖符号提取、静态 ABI 校验与模块打包。

## 快速开始与文档

- **构建工具**：`go build -o airdrop-kit ./cmd/airdrop-kit`
- **原理解析**：[docs/architecture.md](docs/architecture.md)（调用链、方案 B、ABI 坑与 6 层退避）
- **移植指南**：[docs/porting-guide.md](docs/porting-guide.md)（探测、编译、`audit-abi` 与打包）

## 使用边界

- **发往 iOS 需「所有人 10 分钟」**：苹果端校验双向 CA 证书，「仅限联系人」不可用；Mac 可「所有人」。
- **传输短暂断 5 GHz Wi-Fi**：AWDL 占用信道 149（5745 MHz），退出互传页后自动回连。

## 许可与致谢

- 工具与文档采用 [GPL-3.0](LICENSE)；内核与补丁遵循 [GPL-2.0](LICENSES/GPL-2.0-only.txt)。
- 上游致谢与第三方声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
