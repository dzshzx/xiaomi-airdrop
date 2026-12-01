// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"debug/elf"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type deviceProfile struct {
	ModuleID       string
	ModuleName     string
	Author         string
	TargetDevice   string
	TargetKverGlob string
	WLANModname    string
	WLANChipName   string
	StockQCA       string
	StockINI       string
}

func runPackModule(args []string) error {
	fs := flag.NewFlagSet("pack-module", flag.ContinueOnError)
	devPath := fs.String("device", "", "机型配置文件路径（如 devices/pudding.env）")
	tplDir := fs.String("template", "module-template", "KernelSU 模块模板目录")
	koDir := fs.String("ko-dir", "", "包含 <WLAN_MODNAME>.ko、wonder.ko（及可选 libxos_novintf.so）的目录")
	xosDir := fs.String("xos-dir", "", "包含 DomesticXOsComm 与 lib64/*.so 的目录")
	outZip := fs.String("out", "", "输出 KernelSU 模块 .zip 路径")
	ver := fs.String("version", "v1.0.0", "模块版本字符串")
	verCode := fs.Int("version-code", 100, "模块整数版本号")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *devPath == "" || *koDir == "" || *xosDir == "" || *outZip == "" {
		return errors.New("必须指定 --device、--ko-dir、--xos-dir 与 --out")
	}

	prof, err := parseDeviceProfile(*devPath)
	if err != nil {
		return err
	}

	// 校验所有 AArch64 ELF 载荷与内核 vermagic
	koWLAN := filepath.Join(*koDir, prof.WLANModname+".ko")
	koWonder := filepath.Join(*koDir, "wonder.ko")
	if err := validateKO(koWLAN, prof.TargetKverGlob); err != nil {
		return err
	}
	if err := validateKO(koWonder, prof.TargetKverGlob); err != nil {
		return err
	}

	binXOS := resolveFile(*xosDir, "bin/DomesticXOsComm", "DomesticXOsComm")
	if err := validateAArch64ELF(binXOS); err != nil {
		return fmt.Errorf("DomesticXOsComm 校验失败: %w", err)
	}
	libNames := []string{
		"libxos.so",
		"com.domestic.xoscomm-V1-ndk.so",
		"libev.so",
		"libxos_novintf.so",
	}
	libPaths := make(map[string]string, len(libNames))
	for _, name := range libNames {
		p := resolveFile(*xosDir, filepath.Join("lib64", name), name)
		// tools/build-ko.sh 默认将 libxos_novintf.so 输出到 --ko-dir，允许无需手工复制直接打包
		if name == "libxos_novintf.so" {
			if _, statErr := os.Stat(p); statErr != nil {
				if alt := filepath.Join(*koDir, name); fileExists(alt) {
					p = alt
				}
			}
		}
		if err := validateAArch64ELF(p); err != nil {
			return fmt.Errorf("%s 校验失败: %w", name, err)
		}
		libPaths[name] = p
	}

	// 创建输出 ZIP（出错时清理半成品，成功路径显式校验 zf.Close）
	if err := os.MkdirAll(filepath.Dir(*outZip), 0o755); err != nil {
		return err
	}
	zf, err := os.Create(*outZip)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = zf.Close()
			_ = os.Remove(*outZip)
		}
	}()

	zw := zip.NewWriter(zf)
	zwClosed := false
	defer func() {
		if !zwClosed {
			_ = zw.Close()
		}
	}()

	// 1. 写入模板目录文件（跳过由本工具动态生成的元数据文件）
	err = filepath.WalkDir(*tplDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(*tplDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "device.env" || rel == "module.prop" || rel == "module.prop.base" {
			return nil
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, ".sh") || rel == "META-INF/com/google/android/update-binary" {
			mode = 0o755
		}
		return addZipFile(zw, rel, path, mode)
	})
	if err != nil {
		return fmt.Errorf("打包模板失败: %w", err)
	}

	// 2. 写入渲染后的 device.env、module.prop.base 与 module.prop
	devEnvContent := fmt.Sprintf(
		"MODULE_ID=%s\nMODULE_NAME=%s\nTARGET_DEVICE=%s\nTARGET_KVER_GLOB=%s\nWLAN_MODNAME=%s\nWLAN_CHIP_NAME=%s\nSTOCK_QCA=%s\nSTOCK_INI=%s\n",
		posixQuote(prof.ModuleID), posixQuote(prof.ModuleName),
		posixQuote(prof.TargetDevice), posixQuote(prof.TargetKverGlob),
		posixQuote(prof.WLANModname), posixQuote(prof.WLANChipName),
		posixQuote(prof.StockQCA), posixQuote(prof.StockINI),
	)
	if err := addZipBytes(zw, "device.env", []byte(devEnvContent), 0o644); err != nil {
		return err
	}

	propBase := fmt.Sprintf("id=%s\nname=%s\nversion=%s\nversionCode=%d\nauthor=%s\n",
		prof.ModuleID, prof.ModuleName, *ver, *verCode, prof.Author)
	propFull := propBase + fmt.Sprintf(
		"description=[已安装] %s 原生 AirDrop 互通（保留原厂 Wi-Fi 固件，开机异步加载，异常自动退避回原厂）\n",
		prof.TargetDevice,
	)
	if err := addZipBytes(zw, "module.prop.base", []byte(propBase), 0o644); err != nil {
		return err
	}
	if err := addZipBytes(zw, "module.prop", []byte(propFull), 0o644); err != nil {
		return err
	}

	// 3. 写入载荷文件
	if err := addZipFile(zw, "payload/ko/"+prof.WLANModname+".ko", koWLAN, 0o644); err != nil {
		return err
	}
	if err := addZipFile(zw, "payload/ko/wonder.ko", koWonder, 0o644); err != nil {
		return err
	}
	if err := addZipFile(zw, "payload/bin/DomesticXOsComm", binXOS, 0o755); err != nil {
		return err
	}
	for _, name := range libNames {
		if err := addZipFile(zw, "payload/lib64/"+name, libPaths[name], 0o644); err != nil {
			return err
		}
	}

	zwClosed = true
	if err := zw.Close(); err != nil {
		return err
	}
	if err := zf.Close(); err != nil {
		return err
	}
	committed = true
	fmt.Printf("[pack-module] 已生成 %s（模块=%s 机型=%s 内核=%s 驱动=%s）\n",
		*outZip, prof.ModuleID, prof.TargetDevice, prof.TargetKverGlob, prof.WLANModname)
	return nil
}

func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func unquoteEnvValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], `'\''`, "'")
	}
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	return v
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func parseDeviceProfile(path string) (deviceProfile, error) {
	f, err := os.Open(path)
	if err != nil {
		return deviceProfile{}, err
	}
	defer f.Close()

	kv := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		kv[k] = unquoteEnvValue(v)
	}
	if err := sc.Err(); err != nil {
		return deviceProfile{}, err
	}

	p := deviceProfile{
		ModuleID:       kv["MODULE_ID"],
		ModuleName:     kv["MODULE_NAME"],
		Author:         kv["AUTHOR"],
		TargetDevice:   kv["TARGET_DEVICE"],
		TargetKverGlob: kv["TARGET_KVER_GLOB"],
		WLANModname:    kv["WLAN_MODNAME"],
		WLANChipName:   kv["WLAN_CHIP_NAME"],
		StockQCA:       kv["STOCK_QCA"],
		StockINI:       kv["STOCK_INI"],
	}
	if p.Author == "" {
		p.Author = "xiaomi-airdrop"
	}
	if p.ModuleID == "" {
		p.ModuleID = "xiaomi_airdrop_" + p.TargetDevice
	}
	if p.ModuleName == "" {
		p.ModuleName = fmt.Sprintf("Xiaomi AirDrop (%s / 方案 B)", p.TargetDevice)
	}
	if p.StockQCA == "" && p.WLANModname != "" {
		p.StockQCA = "/vendor_dlkm/lib/modules/" + p.WLANModname + ".ko"
	}
	if p.StockINI == "" && p.WLANChipName != "" {
		p.StockINI = "/vendor/firmware/wlan/qca_cld/" + p.WLANChipName + "/WCNSS_qcom_cfg.ini"
	}

	for name, val := range map[string]string{
		"TARGET_DEVICE":    p.TargetDevice,
		"TARGET_KVER_GLOB": p.TargetKverGlob,
		"WLAN_MODNAME":     p.WLANModname,
		"WLAN_CHIP_NAME":   p.WLANChipName,
	} {
		if val == "" {
			return deviceProfile{}, fmt.Errorf("%s 缺少必填字段 %s", path, name)
		}
	}
	return p, nil
}

func resolveFile(base string, candidates ...string) string {
	for _, c := range candidates {
		p := filepath.Join(base, c)
		if fileExists(p) {
			return p
		}
	}
	return filepath.Join(base, candidates[0])
}

func openAArch64ELF(path string, allowedTypes ...elf.Type) (*elf.File, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("无法打开 ELF %s: %w", path, err)
	}
	if f.Class != elf.ELFCLASS64 || f.Machine != elf.EM_AARCH64 {
		f.Close()
		return nil, fmt.Errorf("%s 不是 AArch64 64 位 ELF (class=%v machine=%v)", path, f.Class, f.Machine)
	}
	if len(allowedTypes) > 0 && !slices.Contains(allowedTypes, f.Type) {
		got := f.Type
		f.Close()
		return nil, fmt.Errorf("%s ELF 类型不符 (got=%v want=%v)", path, got, allowedTypes)
	}
	return f, nil
}

func validateAArch64ELF(path string) error {
	f, err := openAArch64ELF(path, elf.ET_DYN, elf.ET_EXEC)
	if err != nil {
		return err
	}
	return f.Close()
}

func validateKO(path, kverGlob string) error {
	f, err := openAArch64ELF(path, elf.ET_REL)
	if err != nil {
		return err
	}
	defer f.Close()
	mi := parseModinfo(f)
	vm := mi["vermagic"]
	if vm == "" {
		return fmt.Errorf("%s 缺少 .modinfo vermagic", path)
	}
	// vermagic 首字段是 kernel release（例如 6.12.69-android16-6-4k）
	fields := strings.Fields(vm)
	if len(fields) == 0 {
		return fmt.Errorf("%s .modinfo vermagic 为空", path)
	}
	krel := fields[0]
	if !posixGlobMatch(kverGlob, krel) {
		return fmt.Errorf("%s vermagic=%q 与 TARGET_KVER_GLOB=%q 不匹配", path, vm, kverGlob)
	}
	return nil
}

// posixGlobMatch 按 POSIX sh case 通配规则匹配字符串（支持 *、?、[a-z]、[!a-z]），与手机端 common.sh 保持一致。
func posixGlobMatch(pattern, s string) bool {
	p, t := []byte(pattern), []byte(s)
	pi, ti := 0, 0
	starP, starT := -1, 0
	for ti < len(t) {
		if pi < len(p) && p[pi] == '*' {
			starP = pi
			pi++
			starT = ti
			continue
		}
		if pi < len(p) && p[pi] == '?' {
			pi++
			ti++
			continue
		}
		if pi < len(p) && p[pi] == '[' {
			if nextP, ok := matchPOSIXClass(p, pi, t[ti]); ok {
				pi = nextP
				ti++
				continue
			}
		} else if pi < len(p) && p[pi] == t[ti] {
			pi++
			ti++
			continue
		}
		if starP >= 0 {
			pi = starP + 1
			starT++
			ti = starT
			continue
		}
		return false
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func matchPOSIXClass(p []byte, start int, ch byte) (int, bool) {
	i := start + 1
	if i >= len(p) {
		return 0, false
	}
	negate := false
	if p[i] == '!' {
		negate = true
		i++
	}
	matched := false
	first := true
	for i < len(p) {
		if p[i] == ']' && !first {
			if negate {
				return i + 1, !matched
			}
			return i + 1, matched
		}
		first = false
		lo := p[i]
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			hi := p[i+2]
			if lo <= ch && ch <= hi {
				matched = true
			}
			i += 3
		} else {
			if ch == lo {
				matched = true
			}
			i++
		}
	}
	// 未闭合的 '[' 按普通字面字符匹配
	return start + 1, ch == '['
}

func addZipReader(zw *zip.Writer, name string, r io.Reader, mode os.FileMode) error {
	hdr := &zip.FileHeader{
		Name:   name,
		Method: zip.Deflate,
	}
	hdr.SetMode(mode)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

func addZipBytes(zw *zip.Writer, name string, data []byte, mode os.FileMode) error {
	return addZipReader(zw, name, bytes.NewReader(data), mode)
}

func addZipFile(zw *zip.Writer, name, srcPath string, mode os.FileMode) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return addZipReader(zw, name, f, mode)
}
