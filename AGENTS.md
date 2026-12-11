# xiaomi-airdrop 开发指南

面向小米高通机型（已实机验证小米 17 / `pudding`）的原生 AirDrop（方案 B：保留原厂 Wi-Fi 固件，不刷分区）开源研究、内核补丁、通用防变砖 KernelSU 模块模板与实验性跨机型移植工具链。

## 公开仓库红线

- **禁止提交闭源二进制与编译产物**：仓库内不得出现 `.ko`、`.so`、`DomesticXOsComm`、`.img`、`.zip`、`.tar.gz` 或提取自手机的固件文件。
- **禁止提交个人与内网信息**：不得出现个人设备名、Wi-Fi SSID、内网 IP、本机绝对路径（如 `/home/<user>/...`）、真实 MAC/序列号或密钥。
- **协议对齐**：仓库根协议 `GPL-3.0-only`；`kernel/wonder/` 与 `patches/` 内核适配遵循 `GPL-2.0-only` 及原文件 SPDX 声明。

## 目录结构

- `cmd/airdrop-kit/`：零依赖 Go 工具链（`extract-symvers`、`audit-abi`、`pack-module`）。
- `kernel/wonder/`：适配小米设备树与 `libxos.so` 的 Wonder 驱动源码（GPL-2.0）。
- `patches/`：面向小米开源 `qcacld-3.0` 的 NDI-PAS / WonderTap 补丁。
- `src/libxos_novintf/`：跳过 VINTF 声明检查的轻量 `LD_PRELOAD` 垫片源码。
- `module-template/`：按 `device.env` 参数化的防变砖 KernelSU 模块模板。
- `devices/`：机型配置文件（含已实机验证的 `pudding.env` 与通用 `template.env`）。
- `tools/`：手机端兼容性探测与素材采集脚本（`probe-device.sh`）及驱动构建包装脚本（`build-ko.sh`）。
- `docs/`：架构原理（`architecture.md`）与实验性跨机型移植指南（`porting-guide.md`）。

## 合入前检查

```bash
bash scripts/check.sh
```

检查项：Go 版本与 `go.mod` 一致且无 `toolchain` 行、`gofmt` 格式检查、`go vet ./...`、`staticcheck ./...`、`go test -count=1 ./...`、全部 `.sh` 脚本语法检查（`sh -n`）、以及公开仓禁入二进制/隐私内容扫描。
