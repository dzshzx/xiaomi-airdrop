// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"fmt"
	"os"
)

func usage() {
	fmt.Fprintf(os.Stderr, `airdrop-kit — 小米高通机型 AirDrop（方案 B）移植、ABI 核对与模块打包工具

用法:
  airdrop-kit extract-symvers --boot <boot.img|Image> --modules-dir <dir> [--modules-dir <dir>...] --out <Module.symvers>
  airdrop-kit audit-abi       --stock-wlan <stock.ko> --built-wlan <built.ko> --built-wonder <wonder.ko> --symvers <Module.symvers> [--chip-name <chip>]
  airdrop-kit pack-module     --device <devices/xxx.env> --template <module-template> --ko-dir <dir> --xos-dir <dir> --out <module.zip> [--version v1.0.0] [--version-code 100]
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "extract-symvers":
		err = runExtractSymvers(os.Args[2:])
	case "audit-abi":
		err = runAuditABI(os.Args[2:])
	case "pack-module":
		err = runPackModule(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}
}
