// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestParseDeviceProfile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "test.env")
	content := `# sample profile
TARGET_DEVICE=pudding
TARGET_KVER_GLOB=6.12.69-android16-6-*
WLAN_MODNAME=qca_cld3_peach_v2
WLAN_CHIP_NAME=peach_v2
`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	prof, err := parseDeviceProfile(p)
	if err != nil {
		t.Fatalf("parseDeviceProfile failed: %v", err)
	}
	if prof.ModuleID != "xiaomi_airdrop_pudding" {
		t.Errorf("unexpected default ModuleID: %q", prof.ModuleID)
	}
	if prof.StockQCA != "/vendor_dlkm/lib/modules/qca_cld3_peach_v2.ko" {
		t.Errorf("unexpected default StockQCA: %q", prof.StockQCA)
	}
	if prof.StockINI != "/vendor/firmware/wlan/qca_cld/peach_v2/WCNSS_qcom_cfg.ini" {
		t.Errorf("unexpected default StockINI: %q", prof.StockINI)
	}
}

func TestReadKernelImageAndroidBootV4Gzip(t *testing.T) {
	dir := t.TempDir()
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	want := []byte("FAKE_ARM64_KERNEL_IMAGE_PAYLOAD")
	if _, err := gw.Write(want); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	kbytes := gzBuf.Bytes()

	img := make([]byte, 4096+len(kbytes))
	copy(img[:8], "ANDROID!")
	binary.LittleEndian.PutUint32(img[8:12], uint32(len(kbytes)))
	binary.LittleEndian.PutUint32(img[40:44], 4) // boot header v4
	copy(img[4096:], kbytes)

	p := filepath.Join(dir, "boot.img")
	if err := os.WriteFile(p, img, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readKernelImage(p)
	if err != nil {
		t.Fatalf("readKernelImage failed: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestExtractVmlinuxSymversSynthetic(t *testing.T) {
	// 构造含 60 个 PREL32 __ksymtab 项 + 字符串表 + __kcrctab 的合成内核镜像
	const n = 60
	names := make([]string, n)
	crcs := make([]uint32, n)
	for i := 0; i < n; i++ {
		names[i] = "sym_" + string([]byte{'a' + byte(i/26), 'a' + byte(i%26)})
		crcs[i] = 0x10000000 + uint32(i)*0x12345
	}

	var strTab bytes.Buffer
	strOffs := make([]int, n)
	for i, s := range names {
		strOffs[i] = strTab.Len()
		strTab.WriteString(s)
		strTab.WriteByte(0)
	}

	const ksymBase = 0x100
	const kcrcBase = 0x800
	const strBase = 0x1000
	img := make([]byte, strBase+strTab.Len()+64)
	copy(img[strBase:], strTab.Bytes())

	for i := 0; i < n; i++ {
		ent := ksymBase + i*12
		nameFieldOff := ent + 4
		rel := (strBase + strOffs[i]) - nameFieldOff
		binary.LittleEndian.PutUint32(img[ent:ent+4], 0)
		binary.LittleEndian.PutUint32(img[nameFieldOff:nameFieldOff+4], uint32(int32(rel)))
		binary.LittleEndian.PutUint32(img[ent+8:ent+12], 0)
		binary.LittleEndian.PutUint32(img[kcrcBase+i*4:kcrcBase+i*4+4], crcs[i])
	}

	anchors := map[string]uint32{
		names[0]:  crcs[0],
		names[17]: crcs[17],
		names[59]: crcs[59],
	}
	syms, matched, mismatched, err := extractVmlinuxSymvers(img, anchors, map[string]symversEntry{})
	if err != nil {
		t.Fatalf("extractVmlinuxSymvers failed: %v", err)
	}
	if len(syms) != n || matched != 3 || mismatched != 0 {
		t.Fatalf("got len=%d matched=%d mismatched=%d", len(syms), matched, mismatched)
	}
	if syms[42].Name != names[42] || syms[42].CRC != crcs[42] {
		t.Fatalf("entry 42 mismatch: %+v", syms[42])
	}
}

func TestCheckCanaryOffsets(t *testing.T) {
	stock := []uint64{0x10, 0x50, 0x710}
	if !checkCanaryOffsets(stock, []uint64{0x50, 0x710}) {
		t.Error("expected matching offsets to pass")
	}
	if checkCanaryOffsets(stock, []uint64{0x50, 0x650}) {
		t.Error("expected shifted 0x650 stack_canary to fail")
	}
}

func TestPosixQuoteAndUnquoteRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "quoted.env")
	wantName := "Xiaomi '17' $TEST"
	content := "MODULE_NAME=" + posixQuote(wantName) + "\n" +
		"TARGET_DEVICE='pudding'\n" +
		"TARGET_KVER_GLOB='6.12.69-android16-6-*'\n" +
		"WLAN_MODNAME='qca_cld3_peach_v2'\n" +
		"WLAN_CHIP_NAME='peach_v2'\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	prof, err := parseDeviceProfile(p)
	if err != nil {
		t.Fatalf("parseDeviceProfile failed: %v", err)
	}
	if prof.ModuleName != wantName {
		t.Fatalf("ModuleName got %q want %q", prof.ModuleName, wantName)
	}
}

func TestPosixGlobMatch(t *testing.T) {
	cases := []struct {
		pat, s string
		want   bool
	}{
		{"6.12.69-android16-6-*", "6.12.69-android16-6-g43b5ab-4k", true},
		{"6.12.69-android16-6-*", "6.6.30-android15-8", false},
		{"6.12.[!0-5]*", "6.12.69", true},
		{"6.12.[!0-5]*", "6.12.40", false},
		{"6.?.69", "6.6.69", true},
		{"6.?.69", "6.12.69", false},
		{"a[bc", "a[bc", true},
	}
	for _, tc := range cases {
		if got := posixGlobMatch(tc.pat, tc.s); got != tc.want {
			t.Errorf("posixGlobMatch(%q, %q) = %v, want %v", tc.pat, tc.s, got, tc.want)
		}
	}
}

func TestExtractVmlinuxSymversUnalignedOverlapAndOrder(t *testing.T) {
	// 构造两段 PREL32 表：
	// - __ksymtab 在 0x100 (0x100 % 12 == 4)，其首锚点 CRC=0xaa1234aa 且在 kcrcBase-3 处人为制造未对齐重叠命中
	// - __ksymtab_gpl 在 0x480 (0x480 % 12 == 0)
	// 验证：未对齐命中不会跳过 4 字节对齐基址，且导出类型按偏移升序标注（非按 align 分组顺序倒置）。
	const n = 55
	var strTab bytes.Buffer
	writeTable := func(img []byte, ksymBase, kcrcBase, strBase int, prefix string, baseCRC uint32) ([]string, []uint32) {
		names := make([]string, n)
		crcs := make([]uint32, n)
		for i := range n {
			names[i] = prefix + string([]byte{'a' + byte(i/26), 'a' + byte(i%26)})
			if i == 0 && prefix == "pub_" {
				crcs[i] = 0xaa1234aa
			} else {
				crcs[i] = baseCRC + uint32(i)*0x1111
			}
			strOff := strTab.Len()
			strTab.WriteString(names[i])
			strTab.WriteByte(0)

			ent := ksymBase + i*12
			nameFieldOff := ent + 4
			rel := (strBase + strOff) - nameFieldOff
			binary.LittleEndian.PutUint32(img[ent:ent+4], 0)
			binary.LittleEndian.PutUint32(img[nameFieldOff:nameFieldOff+4], uint32(int32(rel)))
			binary.LittleEndian.PutUint32(img[ent+8:ent+12], 0)
			binary.LittleEndian.PutUint32(img[kcrcBase+i*4:kcrcBase+i*4+4], crcs[i])
		}
		return names, crcs
	}

	const (
		ksymPubBase = 0x100  // 0x100 % 12 == 4
		ksymGPLBase = 0x480  // 0x480 % 12 == 0
		kcrcPubBase = 0x1000 // 0x1000 % 4 == 0
		kcrcGPLBase = 0x1400
		strBase     = 0x2000
	)
	img := make([]byte, 0x4000)
	pubNames, pubCRCs := writeTable(img, ksymPubBase, kcrcPubBase, strBase, "pub_", 0x20000000)
	gplNames, gplCRCs := writeTable(img, ksymGPLBase, kcrcGPLBase, strBase, "gpl_", 0x30000000)
	copy(img[strBase:], strTab.Bytes())

	// 在 kcrcPubBase-3..kcrcPubBase-1 写入 [0xaa, 0x34, 0x12]，与 kcrcPubBase 处的 0xaa 构成未对齐的 0xaa1234aa
	img[kcrcPubBase-3] = 0xaa
	img[kcrcPubBase-2] = 0x34
	img[kcrcPubBase-1] = 0x12

	anchors := map[string]uint32{
		pubNames[0]:  pubCRCs[0],
		pubNames[10]: pubCRCs[10],
		pubNames[54]: pubCRCs[54],
		gplNames[0]:  gplCRCs[0],
		gplNames[10]: gplCRCs[10],
		gplNames[54]: gplCRCs[54],
	}
	syms, matched, mismatched, err := extractVmlinuxSymvers(img, anchors, map[string]symversEntry{})
	if err != nil {
		t.Fatalf("extractVmlinuxSymvers failed: %v", err)
	}
	if matched != 6 || mismatched != 0 || len(syms) != 2*n {
		t.Fatalf("got len=%d matched=%d mismatched=%d", len(syms), matched, mismatched)
	}
	byName := make(map[string]symversEntry, len(syms))
	for _, s := range syms {
		byName[s.Name] = s
	}
	if byName[pubNames[0]].Export != "EXPORT_SYMBOL" {
		t.Errorf("pub symbol export=%q, want EXPORT_SYMBOL", byName[pubNames[0]].Export)
	}
	if byName[gplNames[0]].Export != "EXPORT_SYMBOL_GPL" {
		t.Errorf("gpl symbol export=%q, want EXPORT_SYMBOL_GPL", byName[gplNames[0]].Export)
	}
}
