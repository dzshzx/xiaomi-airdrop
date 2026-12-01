// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bufio"
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

type sectionReloc struct {
	offset uint64
	sym    elf.Symbol
}

func runAuditABI(args []string) error {
	fs := flag.NewFlagSet("audit-abi", flag.ContinueOnError)
	stockWLAN := fs.String("stock-wlan", "", "原厂 qca_cld3_*.ko 路径")
	builtWLAN := fs.String("built-wlan", "", "自编译 qca_cld3_*.ko 路径")
	builtWonder := fs.String("built-wonder", "", "自编译 wonder.ko 路径")
	symversPath := fs.String("symvers", "", "权威 Module.symvers 路径")
	chipName := fs.String("chip-name", "peach_v2", "芯片 INI 目录名（如 peach_v2 / kiwi_v2）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *stockWLAN == "" || *builtWLAN == "" || *builtWonder == "" || *symversPath == "" {
		return errors.New("必须指定 --stock-wlan、--built-wlan、--built-wonder 与 --symvers")
	}

	symvers, err := loadSymversFile(*symversPath)
	if err != nil {
		return fmt.Errorf("加载 symvers 失败: %w", err)
	}

	stockELF, err := elf.Open(*stockWLAN)
	if err != nil {
		return fmt.Errorf("打开原厂驱动失败: %w", err)
	}
	defer stockELF.Close()
	stockSyms, err := stockELF.Symbols()
	if err != nil {
		return fmt.Errorf("读取原厂驱动符号表失败: %w", err)
	}

	builtWLANELF, err := elf.Open(*builtWLAN)
	if err != nil {
		return fmt.Errorf("打开自编译 WLAN 驱动失败: %w", err)
	}
	defer builtWLANELF.Close()
	builtWLANSyms, err := builtWLANELF.Symbols()
	if err != nil {
		return fmt.Errorf("读取自编译 WLAN 驱动符号表失败: %w", err)
	}

	builtWonderELF, err := elf.Open(*builtWonder)
	if err != nil {
		return fmt.Errorf("打开自编译 wonder.ko 失败: %w", err)
	}
	defer builtWonderELF.Close()
	builtWonderSyms, err := builtWonderELF.Symbols()
	if err != nil {
		return fmt.Errorf("读取自编译 wonder.ko 符号表失败: %w", err)
	}

	failures := 0
	stockMI := parseModinfo(stockELF)
	stockTM, err := getThisModuleRelocs(stockELF, stockSyms)
	if err != nil {
		return fmt.Errorf("解析原厂 this_module 重定位失败: %w", err)
	}
	stockCanary := findSPEL0LoadOffsets(stockELF)

	fmt.Printf("STOCK vermagic=%q this_module=%s sp_el0_offs=%s\n",
		stockMI["vermagic"], formatOffsetMap(stockTM), formatHexSlice(stockCanary))

	for _, item := range []struct {
		label string
		f     *elf.File
		syms  []elf.Symbol
	}{
		{"wonder.ko", builtWonderELF, builtWonderSyms},
		{"wlan.ko", builtWLANELF, builtWLANSyms},
	} {
		mi := parseModinfo(item.f)
		tm, err := getThisModuleRelocs(item.f, item.syms)
		if err != nil {
			fmt.Printf("[%s] FAIL: 无法解析 this_module 重定位: %v\n", item.label, err)
			failures++
			continue
		}
		canary := findSPEL0LoadOffsets(item.f)
		imports, err := readKOImportCRCs(item.f)
		if err != nil {
			fmt.Printf("[%s] FAIL: 无法解析导入 CRC: %v\n", item.label, err)
			failures++
			continue
		}

		okVM := mi["vermagic"] != "" && mi["vermagic"] == stockMI["vermagic"]
		okTM := maps.Equal(tm, stockTM)
		okCanary := checkCanaryOffsets(stockCanary, canary)
		var badCRCs []string
		for name, got := range imports {
			exp, ok := symvers[name]
			if !ok || exp != got {
				badCRCs = append(badCRCs, fmt.Sprintf("%s(got=0x%08x exp=0x%08x)", name, got, exp))
			}
		}
		okCRC := len(badCRCs) == 0 && len(imports) > 0

		fmt.Printf("[%s] vermagic=%s this_module=%s(%s) sp_el0=%s(%s) crc=%d/%d\n",
			item.label, okStr(okVM), okStr(okTM), formatOffsetMap(tm),
			okStr(okCanary), formatHexSlice(canary), len(imports)-len(badCRCs), len(imports))
		if !okVM {
			fmt.Printf("  vermagic mismatch: got=%q want=%q\n", mi["vermagic"], stockMI["vermagic"])
		}
		if !okTM {
			fmt.Printf("  this_module mismatch (可能导致 [permanent]): got=%s want=%s\n", formatOffsetMap(tm), formatOffsetMap(stockTM))
		}
		if !okCanary {
			fmt.Printf("  SP_EL0 stack_canary 偏移异常 (请检查 CONFIG_SCHED_CLASS_EXT): got=%s stock=%s\n",
				formatHexSlice(canary), formatHexSlice(stockCanary))
		}
		if !okCRC {
			slices.Sort(badCRCs)
			fmt.Printf("  CRC 失配示例: %s\n", strings.Join(badCRCs[:min(len(badCRCs), 10)], ", "))
		}
		if !(okVM && okTM && okCanary && okCRC) {
			failures++
		}
	}

	// 核对 wlan_hdd_cfg80211_ops 大小与全部回调偏移
	sSize, sOps, err := getStructRelocs(stockELF, stockSyms, "wlan_hdd_cfg80211_ops")
	if err != nil {
		return fmt.Errorf("解析原厂 wlan_hdd_cfg80211_ops 失败: %w", err)
	}
	bSize, bOps, err := getStructRelocs(builtWLANELF, builtWLANSyms, "wlan_hdd_cfg80211_ops")
	if err != nil {
		return fmt.Errorf("解析自编译 wlan_hdd_cfg80211_ops 失败: %w", err)
	}
	opsDiffs := diffOffsetMaps(sOps, bOps)
	okOps := sSize == bSize && len(opsDiffs) == 0
	fmt.Printf("[wlan_hdd_cfg80211_ops] size=0x%x (stock=0x%x) diffs=%d %s\n", bSize, sSize, len(opsDiffs), okStr(okOps))
	if !okOps {
		failures++
		for i, d := range opsDiffs {
			if i >= 12 {
				break
			}
			fmt.Printf("  %s\n", d)
		}
	}

	// 核对 wonder_mac80211_ops 关键回调（GKI 6.12 精确校对字节偏移；其他内核版本校对必需回调符号）
	wSize, wOps, err := getStructRelocs(builtWonderELF, builtWonderSyms, "wonder_mac80211_ops")
	if err != nil {
		return fmt.Errorf("解析 wonder_mac80211_ops 失败: %w", err)
	}
	okWOps := true
	if strings.HasPrefix(stockMI["vermagic"], "6.12.") {
		reqNonZero := []uint64{0x00, 0x08, 0x10, 0x30, 0x40, 0x48, 0x80, 0x108, 0x110, 0x250, 0x258, 0x260, 0x2f0}
		for _, off := range reqNonZero {
			if _, ok := wOps[off]; !ok {
				okWOps = false
				break
			}
		}
		if _, hasAssign := wOps[0x268]; hasAssign {
			okWOps = false
		}
		if _, hasUnassign := wOps[0x270]; hasUnassign {
			okWOps = false
		}
		fmt.Printf("[wonder_mac80211_ops] size=0x%x add_chanctx=%s wake_tx_queue=%s %s\n",
			wSize, wOps[0x250], wOps[0x2f0], okStr(okWOps))
	} else {
		// 非 6.12 内核的 struct ieee80211_ops 偏移随版本变化，且 static 回调重定位指向 .text 节符号，
		// 因此改核对 ops 结构体非空、首项 .tx (+0x00) 已绑定且填充了足够的回调项。
		okWOps = wSize > 0 && wOps[0x00] != "" && len(wOps) >= 10
		fmt.Printf("[wonder_mac80211_ops] size=0x%x callbacks=%d (non-6.12 layout check) %s\n",
			wSize, len(wOps), okStr(okWOps))
	}
	if !okWOps {
		failures++
	}

	// 核对 WCNSS_qcom_cfg.ini 路径与 /dev/wlan (wlan_hdd_state_fops)
	wantINI := "wlan/qca_cld/" + *chipName + "/WCNSS_qcom_cfg.ini"
	hasINI, err := elfContainsString(builtWLANELF, *builtWLAN, wantINI)
	if err != nil {
		return err
	}
	hasCtrlDev := hasSymbol(builtWLANSyms, "wlan_hdd_state_fops")
	okINI := hasINI && hasCtrlDev
	fmt.Printf("[INI & /dev/wlan] ini(%s)=%v ctrl_dev=%v %s\n", wantINI, hasINI, hasCtrlDev, okStr(okINI))
	if !okINI {
		failures++
	}

	// 核对 KCFI 类型哈希
	stockKCFI := getKCFIHashes(stockSyms)
	builtKCFI := getKCFIHashes(builtWLANSyms)
	commonKCFI := 0
	badKCFI := 0
	for name, sh := range stockKCFI {
		if bh, ok := builtKCFI[name]; ok {
			commonKCFI++
			if bh != sh {
				badKCFI++
			}
		}
	}
	okKCFI := badKCFI == 0 && commonKCFI > 0
	fmt.Printf("[KCFI] matched=%d/%d %s\n", commonKCFI-badKCFI, commonKCFI, okStr(okKCFI))
	if !okKCFI {
		failures++
	}

	if failures > 0 {
		return fmt.Errorf("ABI 核对未通过（共 %d 项失败），禁止上机加载", failures)
	}
	fmt.Println("ABI_AUDIT_PASS: 所有项均与原厂内核完全对齐")
	return nil
}

func elfContainsString(f *elf.File, path, needle string) (bool, error) {
	nb := []byte(needle)
	for _, sec := range f.Sections {
		if !strings.HasPrefix(sec.Name, ".rodata") {
			continue
		}
		if data, err := sec.Data(); err == nil && bytes.Contains(data, nb) {
			return true, nil
		}
	}

	// 回退到 64 KB 滑动窗口流式扫描，避免一次性读入带调试段的超大 .ko
	raw, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer raw.Close()

	const chunkSize = 64 * 1024
	overlap := max(len(nb)-1, 0)
	buf := make([]byte, overlap+chunkSize)
	carry := 0
	for {
		n, rerr := raw.Read(buf[carry:])
		if n > 0 {
			window := buf[:carry+n]
			if bytes.Contains(window, nb) {
				return true, nil
			}
			if overlap > 0 {
				keep := min(overlap, len(window))
				copy(buf, window[len(window)-keep:])
				carry = keep
			}
		}
		if errors.Is(rerr, io.EOF) {
			return false, nil
		}
		if rerr != nil {
			return false, rerr
		}
	}
}

func loadSymversFile(path string) (map[string]uint32, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	res := make(map[string]uint32)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[0], 0, 32)
		if err != nil {
			continue
		}
		res[fields[1]] = uint32(v)
	}
	return res, sc.Err()
}

func parseModinfo(f *elf.File) map[string]string {
	out := make(map[string]string)
	sec := f.Section(".modinfo")
	if sec == nil {
		return out
	}
	data, err := sec.Data()
	if err != nil {
		return out
	}
	for _, entry := range bytes.Split(data, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		k, v, ok := strings.Cut(string(entry), "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

func readSectionRelocs(f *elf.File, syms []elf.Symbol, relaName string) ([]sectionReloc, bool, error) {
	rela := f.Section(relaName)
	if rela == nil {
		return nil, false, nil
	}
	data, err := rela.Data()
	if err != nil {
		return nil, true, err
	}
	relocs := make([]sectionReloc, 0, len(data)/24)
	for off := 0; off+24 <= len(data); off += 24 {
		rOff := binary.LittleEndian.Uint64(data[off : off+8])
		rInfo := binary.LittleEndian.Uint64(data[off+8 : off+16])
		symIdx := elf.R_SYM64(rInfo)
		if symIdx > 0 && uint64(symIdx-1) < uint64(len(syms)) {
			relocs = append(relocs, sectionReloc{offset: rOff, sym: syms[symIdx-1]})
		}
	}
	return relocs, true, nil
}

func getThisModuleRelocs(f *elf.File, syms []elf.Symbol) (map[string]uint64, error) {
	relocs, found, err := readSectionRelocs(f, syms, ".rela.gnu.linkonce.this_module")
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("缺少 .rela.gnu.linkonce.this_module 节")
	}
	res := make(map[string]uint64, len(relocs))
	for _, r := range relocs {
		res[r.sym.Name] = r.offset
	}
	return res, nil
}

func getStructRelocs(f *elf.File, syms []elf.Symbol, symName string) (uint64, map[uint64]string, error) {
	var target *elf.Symbol
	for i := range syms {
		if syms[i].Name == symName {
			target = &syms[i]
			break
		}
	}
	if target == nil {
		return 0, nil, fmt.Errorf("未找到符号 %s", symName)
	}
	if int(target.Section) >= len(f.Sections) {
		return 0, nil, fmt.Errorf("符号 %s 节索引无效", symName)
	}
	secName := f.Sections[target.Section].Name
	relocs, found, err := readSectionRelocs(f, syms, ".rela"+secName)
	if err != nil {
		return 0, nil, err
	}
	if !found {
		return target.Size, map[uint64]string{}, nil
	}
	fields := make(map[uint64]string)
	for _, r := range relocs {
		if r.offset < target.Value || r.offset-target.Value >= target.Size {
			continue
		}
		name := r.sym.Name
		if name == "" && elf.ST_TYPE(r.sym.Info) == elf.STT_SECTION && int(r.sym.Section) < len(f.Sections) {
			name = f.Sections[r.sym.Section].Name
		}
		fields[r.offset-target.Value] = name
	}
	return target.Size, fields, nil
}

// findSPEL0LoadOffsets 直接解码 ARM64 .text 中的 `mrs xRt, SP_EL0` 紧跟 `ldr x*, [xRt, #imm]`，
// 提取所有经 current(SP_EL0) 访问的 struct task_struct 字段偏移（包含 stack_canary）。
func findSPEL0LoadOffsets(f *elf.File) []uint64 {
	sec := f.Section(".text")
	if sec == nil {
		return nil
	}
	data, err := sec.Data()
	if err != nil {
		return nil
	}
	seen := make(map[uint64]struct{})
	for off := 0; off+8 <= len(data); off += 4 {
		i1 := binary.LittleEndian.Uint32(data[off : off+4])
		// mrs xRt, SP_EL0: 0xd5384100 | Rt
		if i1&0xffffffe0 != 0xd5384100 {
			continue
		}
		rt := i1 & 0x1f
		i2 := binary.LittleEndian.Uint32(data[off+4 : off+8])
		// ldr xRt2, [xRn, #imm12*8]: 0xf9400000 | (imm12<<10) | (Rn<<5) | Rt2
		if i2&0xffc00000 != 0xf9400000 {
			continue
		}
		rn := (i2 >> 5) & 0x1f
		if rn != rt {
			continue
		}
		imm := uint64((i2>>10)&0xfff) * 8
		seen[imm] = struct{}{}
	}
	return slices.Sorted(maps.Keys(seen))
}

func checkCanaryOffsets(stock, built []uint64) bool {
	if len(built) == 0 {
		return false
	}
	stockSet := make(map[uint64]struct{}, len(stock))
	for _, v := range stock {
		stockSet[v] = struct{}{}
	}
	// 自编译模块经 SP_EL0 读取的每一个 64 位字段偏移（含 stack_canary）都应落在原厂合法偏移集合内
	for _, v := range built {
		if _, ok := stockSet[v]; !ok {
			return false
		}
	}
	return true
}

func getKCFIHashes(syms []elf.Symbol) map[string]uint64 {
	out := make(map[string]uint64)
	for _, s := range syms {
		if strings.HasPrefix(s.Name, "__kcfi_typeid_") {
			out[s.Name] = s.Value
		}
	}
	return out
}

func hasSymbol(syms []elf.Symbol, name string) bool {
	for _, s := range syms {
		if s.Name == name {
			return true
		}
	}
	return false
}

func diffOffsetMaps(stock, built map[uint64]string) []string {
	all := make(map[uint64]struct{}, len(stock)+len(built))
	for k := range stock {
		all[k] = struct{}{}
	}
	for k := range built {
		all[k] = struct{}{}
	}
	var diffs []string
	for _, k := range slices.Sorted(maps.Keys(all)) {
		sv := stock[k]
		bv := built[k]
		if sv != bv {
			if sv == "" {
				sv = "-"
			}
			if bv == "" {
				bv = "-"
			}
			diffs = append(diffs, fmt.Sprintf("+0x%03x: stock=%s built=%s", k, sv, bv))
		}
	}
	return diffs
}

func formatOffsetMap(m map[string]uint64) string {
	keys := slices.Sorted(maps.Keys(m))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=0x%x", k, m[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func formatHexSlice(s []uint64) string {
	parts := make([]string, 0, len(s))
	for _, v := range s {
		parts = append(parts, fmt.Sprintf("0x%x", v))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func okStr(b bool) string {
	if b {
		return "OK"
	}
	return "FAIL"
}
