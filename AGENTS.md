# xiaomi-airdrop 开发指南

- **方案边界**：保留原厂固件不刷分区（方案 B）；详见 `docs/architecture.md`、`docs/porting-guide.md`。
- **禁入闭源**：不得提交 `.ko`/`.so`/`DomesticXOsComm`/`.img`/`.zip`/`.tar.gz` 或提取固件。
- **公开仓脱敏**：不得出现个人设备名、Wi-Fi SSID、内网 IP、本机绝对路径、真实 MAC/序列号或密钥。
- **协议边界**：仓根 `GPL-3.0-only`；`kernel/wonder/`、`patches/` 保持 `GPL-2.0-only`/SPDX。
- **合入前检查**：`bash scripts/check.sh`。
