// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"debug/elf"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string     { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error { *s = append(*s, v); return nil }

type symversEntry struct {
	CRC       uint32
	Name      string
	Module    string
	Export    string
	Namespace string
}

type ksymRun struct {
	start int
	names []string
}

func runExtractSymvers(args []string) error {
	fs := flag.NewFlagSet("extract-symvers", flag.ContinueOnError)
	bootPath := fs.String("boot", "", "手机提取的原厂 boot.img 或解压后的 ARM64 内核 Image")
	outPath := fs.String("out", "", "输出 Module.symvers 路径")
	var modDirs stringSliceFlag
	fs.Var(&modDirs, "modules-dir", "原厂 .ko 目录（可重复传入，如 vendor_dlkm_modules、system_dlkm_modules）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *bootPath == "" || *outPath == "" || len(modDirs) == 0 {
		return errors.New("必须指定 --boot、至少一个 --modules-dir 与 --out")
	}

	// 1. 扫描全部原厂 .ko 的导入 CRC 与导出符号
	koImports := make(map[string]uint32)
	koExports := make(map[string]symversEntry)
	koCount := 0
	for _, dir := range modDirs {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(path, ".ko") {
				return nil
			}
			koCount++
			imp, exp, err := parseKOModuleSymbols(path)
			if err != nil {
				return fmt.Errorf("解析 %s 失败: %w", path, err)
			}
			for k, v := range imp {
				koImports[k] = v
			}
			for _, e := range exp {
				koExports[e.Name] = e
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if koCount == 0 {
		return errors.New("在 --modules-dir 中未找到任何 .ko 文件")
	}
	fmt.Printf("[extract-symvers] 已扫描 %d 个原厂 .ko：导出 %d 个符号，导入 %d 个唯一 CRC\n",
		koCount, len(koExports), len(koImports))

	// 2. 读取并解压 boot.img / 内核 Image
	kernelImg, err := readKernelImage(*bootPath)
	if err != nil {
		return fmt.Errorf("读取内核镜像失败: %w", err)
	}
	fmt.Printf("[extract-symvers] 内核 Image 大小: %d 字节\n", len(kernelImg))

	// 3. 从内核 Image 提取 __ksymtab/__ksymtab_gpl 并通过原厂 .ko 导入 CRC 锚定 __kcrctab
	vmlinuxSyms, matched, mismatched, err := extractVmlinuxSymvers(kernelImg, koImports, koExports)
	if err != nil {
		return err
	}
	fmt.Printf("[extract-symvers] vmlinux 提取 %d 个符号（交叉核对原厂 .ko 导入: %d 命中，%d 失配）\n",
		len(vmlinuxSyms), matched, mismatched)
	if mismatched > 0 {
		return fmt.Errorf("vmlinux CRC 交叉核对发现 %d 处失配，拒绝写出不安全 symvers", mismatched)
	}

	// 4. 合并 vmlinux 导出、.ko 导出，以及未能定位在 vmlinux 的剩余 .ko 导入兜底
	merged := make(map[string]symversEntry, len(vmlinuxSyms)+len(koExports))
	for _, e := range vmlinuxSyms {
		merged[e.Name] = e
	}
	for _, e := range koExports {
		merged[e.Name] = e
	}
	fallbackCount := 0
	for name, crc := range koImports {
		if _, ok := merged[name]; !ok {
			merged[name] = symversEntry{
				CRC:    crc,
				Name:   name,
				Module: "vmlinux",
				Export: "EXPORT_SYMBOL",
			}
			fallbackCount++
		}
	}
	if fallbackCount > 0 {
		fmt.Printf("[extract-symvers] 额外补充来自 .ko 导入表的 %d 个符号\n", fallbackCount)
	}

	// 5. 排序并写出标准 Module.symvers
	names := slices.Sorted(maps.Keys(merged))
	var buf bytes.Buffer
	for _, name := range names {
		e := merged[name]
		if e.Namespace != "" {
			fmt.Fprintf(&buf, "0x%08x\t%s\t%s\t%s\t%s\n", e.CRC, e.Name, e.Module, e.Export, e.Namespace)
		} else {
			fmt.Fprintf(&buf, "0x%08x\t%s\t%s\t%s\n", e.CRC, e.Name, e.Module, e.Export)
		}
	}
	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, buf.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("[extract-symvers] 已写出 %s（共 %d 条符号）\n", *outPath, len(names))
	return nil
}

// readKernelImage 支持 Android boot.img (v0..v4) 及原始/gzip 压缩的 ARM64 内核 Image。
func readKernelImage(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}

	// 管道/FIFO 或块设备（st.Size()==0 / 不可 seek）走顺序读入
	if !st.Mode().IsRegular() {
		raw, err := io.ReadAll(f)
		if err != nil {
			return nil, err
		}
		payload, err := extractBootPayloadBytes(raw)
		if err != nil {
			return nil, err
		}
		return maybeGunzip(bufio.NewReader(bytes.NewReader(payload)), int64(len(payload)))
	}

	fileSize := st.Size()
	var hdr [44]byte
	hdrN, err := io.ReadFull(f, hdr[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}

	var (
		src         io.Reader = f
		payloadSize int64     = fileSize
	)
	if fileSize >= 4096 && hdrN >= 44 && string(hdr[:8]) == "ANDROID!" {
		pageSize, ksize, err := parseBootHeader(hdr[:], fileSize)
		if err != nil {
			return nil, err
		}
		if _, err := f.Seek(pageSize, io.SeekStart); err != nil {
			return nil, err
		}
		src = io.LimitReader(f, ksize)
		payloadSize = ksize
	} else {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
	}

	return maybeGunzip(bufio.NewReader(src), payloadSize)
}

func parseBootHeader(hdr []byte, totalSize int64) (pageSize, ksize int64, err error) {
	hdrVer := binary.LittleEndian.Uint32(hdr[40:44])
	ksize = int64(binary.LittleEndian.Uint32(hdr[8:12]))
	pageSize = 4096
	if hdrVer < 3 {
		if ps := int64(binary.LittleEndian.Uint32(hdr[36:40])); ps > 0 {
			pageSize = ps
		}
	}
	if ksize <= 0 || pageSize+ksize > totalSize {
		return 0, 0, fmt.Errorf("boot.img 头长度越界 (page=%d ksize=%d file=%d)", pageSize, ksize, totalSize)
	}
	return pageSize, ksize, nil
}

func extractBootPayloadBytes(raw []byte) ([]byte, error) {
	if len(raw) >= 4096 && string(raw[:8]) == "ANDROID!" {
		pageSize, ksize, err := parseBootHeader(raw[:44], int64(len(raw)))
		if err != nil {
			return nil, err
		}
		return raw[pageSize : pageSize+ksize], nil
	}
	return raw, nil
}

func maybeGunzip(br *bufio.Reader, payloadSize int64) ([]byte, error) {
	magic, _ := br.Peek(2)
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("解压 gzip 内核失败: %w", err)
		}
		defer gz.Close()
		out, err := io.ReadAll(gz)
		if err != nil {
			return nil, fmt.Errorf("读取 gzip 内核失败: %w", err)
		}
		return out, nil
	}
	out := make([]byte, payloadSize)
	if _, err := io.ReadFull(br, out); err != nil {
		return nil, err
	}
	return out, nil
}

// parseKOModuleSymbols 从单个 .ko 提取其导入的符号 CRC（支持 6.12+ __version_ext_* 与传统 __versions）及导出的符号 CRC。
func parseKOModuleSymbols(path string) (map[string]uint32, []symversEntry, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	imports, err := readKOImportCRCs(f)
	if err != nil {
		return nil, nil, err
	}

	modName := strings.TrimSuffix(filepath.Base(path), ".ko")
	if mi := parseModinfo(f); mi["name"] != "" {
		modName = mi["name"]
	}

	exports := readKOExportCRCs(f, modName)
	return imports, exports, nil
}

func readKOImportCRCs(f *elf.File) (map[string]uint32, error) {
	imports := make(map[string]uint32)

	// GKI 6.12+ 扩展格式：__version_ext_crcs + __version_ext_names
	crcSec := f.Section("__version_ext_crcs")
	namSec := f.Section("__version_ext_names")
	if crcSec != nil && namSec != nil {
		crcBytes, err := crcSec.Data()
		if err != nil {
			return nil, err
		}
		namBytes, err := namSec.Data()
		if err != nil {
			return nil, err
		}
		rawNames := bytes.Split(namBytes, []byte{0})
		var names []string
		for _, b := range rawNames {
			if len(b) > 0 {
				names = append(names, string(b))
			}
		}
		if len(crcBytes)/4 != len(names) {
			return nil, fmt.Errorf("__version_ext_crcs 数量(%d) != __version_ext_names 数量(%d)", len(crcBytes)/4, len(names))
		}
		for i, name := range names {
			imports[name] = binary.LittleEndian.Uint32(crcBytes[i*4 : i*4+4])
		}
	}

	// 传统格式：__versions（每项 64 字节：8 字节 CRC + 56 字节 C 字符串；Linux 6.10+ 可与 __version_ext_* 并存）
	verSec := f.Section("__versions")
	if verSec != nil {
		data, err := verSec.Data()
		if err != nil {
			return nil, err
		}
		for off := 0; off+64 <= len(data); off += 64 {
			crc := uint32(binary.LittleEndian.Uint64(data[off : off+8]))
			raw := data[off+8 : off+64]
			if nul := bytes.IndexByte(raw, 0); nul >= 0 {
				raw = raw[:nul]
			}
			if len(raw) > 0 {
				imports[string(raw)] = crc
			}
		}
	}
	return imports, nil
}

func readKOExportCRCs(f *elf.File, modName string) []symversEntry {
	syms, err := f.Symbols()
	if err != nil {
		return nil
	}

	secData := make(map[string][]byte, 2)
	for _, secName := range []string{"__kcrctab", "__kcrctab_gpl"} {
		sec := f.Section(secName)
		if sec == nil {
			continue
		}
		if data, derr := sec.Data(); derr == nil {
			secData[secName] = data
		}
	}

	// 读取 __kcrctab 与 __kcrctab_gpl 中的 4 字节 CRC（对应 __crc_<name> 符号）
	crcBySym := make(map[string]uint32)
	exportType := make(map[string]string)
	for _, s := range syms {
		symName, ok := strings.CutPrefix(s.Name, "__crc_")
		if !ok {
			continue
		}
		if s.Section == elf.SHN_ABS {
			crcBySym[symName] = uint32(s.Value)
			exportType[symName] = "EXPORT_SYMBOL"
			continue
		}
		if int(s.Section) >= len(f.Sections) {
			continue
		}
		secName := f.Sections[s.Section].Name
		data, ok := secData[secName]
		if !ok || s.Value > uint64(len(data)) || uint64(len(data))-s.Value < 4 {
			continue
		}
		crcBySym[symName] = binary.LittleEndian.Uint32(data[s.Value : s.Value+4])
		if secName == "__kcrctab_gpl" {
			exportType[symName] = "EXPORT_SYMBOL_GPL"
		} else {
			exportType[symName] = "EXPORT_SYMBOL"
		}
	}
	if len(crcBySym) == 0 {
		return nil
	}

	// 若 __crc_* 为 ABS 符号，利用 __ksymtab_gpl 判断 EXPORT_SYMBOL_GPL
	for _, s := range syms {
		symName, ok := strings.CutPrefix(s.Name, "__ksymtab_")
		if !ok || int(s.Section) >= len(f.Sections) {
			continue
		}
		if f.Sections[s.Section].Name != "__ksymtab_gpl" {
			continue
		}
		if _, exists := crcBySym[symName]; exists {
			exportType[symName] = "EXPORT_SYMBOL_GPL"
		}
	}

	out := make([]symversEntry, 0, len(crcBySym))
	for name, crc := range crcBySym {
		out = append(out, symversEntry{
			CRC:    crc,
			Name:   name,
			Module: modName,
			Export: exportType[name],
		})
	}
	return out
}

func isValidCIdent(b []byte) bool {
	if len(b) < 2 || len(b) > 128 {
		return false
	}
	for i, c := range b {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

func readCIdentBytes(img []byte, pos int) ([]byte, bool) {
	if pos < 0 || pos >= len(img) {
		return nil, false
	}
	limit := min(pos+129, len(img))
	nul := bytes.IndexByte(img[pos:limit], 0)
	if nul <= 0 {
		return nil, false
	}
	ident := img[pos : pos+nul]
	if !isValidCIdent(ident) {
		return nil, false
	}
	return ident, true
}

func readCStringAt(img []byte, pos int) (string, bool) {
	b, ok := readCIdentBytes(img, pos)
	if !ok {
		return "", false
	}
	return string(b), true
}

// extractVmlinuxSymvers 在未带 ELF 头的 ARM64 内核 Image 中定位 PREL32 __ksymtab/__ksymtab_gpl
// 与对应的 __kcrctab/__kcrctab_gpl，并通过原厂 .ko 的导入 CRC 集合进行零失配锚定与验证。
func extractVmlinuxSymvers(img []byte, koImports map[string]uint32, koExports map[string]symversEntry) ([]symversEntry, int, int, error) {
	// 仅用属于 vmlinux 的原厂导入 CRC（排除其他 .ko 导出的符号）作为锚点
	vmlinuxAnchors := make(map[string]uint32)
	for name, crc := range koImports {
		if _, isKO := koExports[name]; !isKO {
			vmlinuxAnchors[name] = crc
		}
	}

	// 1. 扫描所有按字典序升序排列且长度 >= 50 的 PREL32 struct kernel_symbol 连续表
	//    struct kernel_symbol { int value_offset; int name_offset; int namespace_offset; } (12 bytes)
	var runs []ksymRun
	for align := 0; align < 12; align += 4 {
		i := align
		for i+12 <= len(img) {
			nameOff := int(int32(binary.LittleEndian.Uint32(img[i+4 : i+8])))
			prev, ok := readCIdentBytes(img, i+4+nameOff)
			if !ok {
				i += 12
				continue
			}
			// 零分配统计严格字典序升序的连续符号数
			count := 1
			j := i + 12
			for j+12 <= len(img) {
				no := int(int32(binary.LittleEndian.Uint32(img[j+4 : j+8])))
				nsOff := int(int32(binary.LittleEndian.Uint32(img[j+8 : j+12])))
				if nsOff != 0 {
					nsPos := j + 8 + nsOff
					if nsPos < 0 || nsPos >= len(img) {
						break
					}
				}
				cand, cok := readCIdentBytes(img, j+4+no)
				if !cok || bytes.Compare(cand, prev) <= 0 {
					break
				}
				prev = cand
				count++
				j += 12
			}
			if count >= 50 {
				names := make([]string, count)
				for k := range count {
					off := i + k*12
					no := int(int32(binary.LittleEndian.Uint32(img[off+4 : off+8])))
					s, _ := readCStringAt(img, off+4+no)
					names[k] = s
				}
				runs = append(runs, ksymRun{start: i, names: names})
			}
			i = j
		}
	}

	if len(runs) == 0 {
		return nil, 0, 0, errors.New("未在内核 Image 中找到 PREL32 __ksymtab 表（请确认内核未加密或已解压）")
	}

	// 按镜像内实际起始偏移排序，保证 __ksymtab 排在 __ksymtab_gpl 之前
	slices.SortFunc(runs, func(a, b ksymRun) int {
		return cmp.Compare(a.start, b.start)
	})

	// 2. 对每个 __ksymtab 段（通常为 __ksymtab 与 __ksymtab_gpl 两段），在镜像中搜索与之对齐的 __kcrctab 数组
	var out []symversEntry
	totalMatched := 0
	totalMismatched := 0
	matchedRuns := 0

	for _, run := range runs {
		type anchor struct {
			idx int
			crc uint32
		}
		var anchors []anchor
		for idx, name := range run.names {
			if crc, ok := vmlinuxAnchors[name]; ok {
				anchors = append(anchors, anchor{idx: idx, crc: crc})
			}
		}
		if len(anchors) < 3 {
			continue
		}

		// 用首锚点字节模式搜索候选 __kcrctab 起始偏移，命中首个全部锚点匹配的基址即停止
		var needle [4]byte
		binary.LittleEndian.PutUint32(needle[:], anchors[0].crc)
		bestBase := -1
		for searchPos := 0; searchPos < len(img); {
			rel := bytes.Index(img[searchPos:], needle[:])
			if rel < 0 {
				break
			}
			pos := searchPos + rel
			if pos%4 != 0 {
				searchPos = (pos + 3) &^ 3
				continue
			}
			searchPos = pos + 4
			base := pos - anchors[0].idx*4
			if base < 0 || base+len(run.names)*4 > len(img) {
				continue
			}
			allMatch := true
			for _, a := range anchors {
				if binary.LittleEndian.Uint32(img[base+a.idx*4:base+a.idx*4+4]) != a.crc {
					allMatch = false
					break
				}
			}
			if allMatch {
				bestBase = base
				break
			}
		}
		if bestBase < 0 {
			continue
		}

		exportKind := "EXPORT_SYMBOL"
		if matchedRuns > 0 {
			exportKind = "EXPORT_SYMBOL_GPL"
		}
		matchedRuns++
		for idx, name := range run.names {
			crc := binary.LittleEndian.Uint32(img[bestBase+idx*4 : bestBase+idx*4+4])
			// 读取可选 namespace
			symOff := run.start + idx*12
			nsOff := int(int32(binary.LittleEndian.Uint32(img[symOff+8 : symOff+12])))
			ns := ""
			if nsOff != 0 {
				if s, ok := readCStringAt(img, symOff+8+nsOff); ok {
					ns = s
				}
			}
			if expCRC, ok := vmlinuxAnchors[name]; ok {
				if expCRC == crc {
					totalMatched++
				} else {
					totalMismatched++
				}
			}
			out = append(out, symversEntry{
				CRC:       crc,
				Name:      name,
				Module:    "vmlinux",
				Export:    exportKind,
				Namespace: ns,
			})
		}
	}

	if len(out) == 0 {
		return nil, 0, 0, errors.New("已发现 __ksymtab 候选段但未能用原厂 .ko 锚定 __kcrctab")
	}
	return out, totalMatched, totalMismatched, nil
}
