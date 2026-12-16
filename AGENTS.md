# xiaomi-airdrop 开发指南

- **方案边界**：坚持方案 B（保留原厂 Wi-Fi 固件，不刷分区）；架构原理见 `docs/architecture.md`，跨机型移植见 `docs/porting-guide.md`。
- **禁止入库闭源与固件**：不得提交 `.ko`、`.so`、`DomesticXOsComm`、`.img`、`.zip`、`.tar.gz` 或手机提取固件。
- **公开仓脱敏**：不得出现个人设备名、Wi-Fi SSID、内网 IP、本机绝对路径、真实 MAC/序列号或密钥。
- **协议边界**：仓根 `GPL-3.0-only`；`kernel/wonder/` 与 `patches/` 保持 `GPL-2.0-only` 及原文件 SPDX 声明。
- **合入前检查**：`bash scripts/check.sh`。
