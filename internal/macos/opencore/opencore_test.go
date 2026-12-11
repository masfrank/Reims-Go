package opencore

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nwflower/reims-go/internal/i18n"
)

const sampleConfigPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>NVRAM</key>
	<dict>
		<key>Add</key>
		<dict>
			<key>4D1EDE05-38C7-4A6A-9CC6-4BCCA8B38C14</key>
			<dict>
				<key>DefaultBackgroundColor</key>
				<data>
				AAAAAA==
				</data>
			</dict>
			<key>7C436110-AB2A-4BBB-A880-FE41995C9F82</key>
			<dict>
				<key>#INFO (prev-lang:kbd)</key>
				<string>en:252 (ABC), set 656e3a323532</string>
				<key>boot-args</key>
				<string>keepsyms=1 tlbto_us=0 vti=9</string>
				<key>csr-active-config</key>
				<data>
				AAAAAA==
				</data>
				<key>prev-lang:kbd</key>
				<data>
				ZW4tVVM6MA==
				</data>
				<key>run-efi-updater</key>
				<string>No</string>
			</dict>
		</dict>
		<key>Delete</key>
		<dict>
			<key>7C436110-AB2A-4BBB-A880-FE41995C9F82</key>
			<array>
				<string>boot-args</string>
				<string>csr-active-config</string>
				<string>prev-lang:kbd</string>
			</array>
		</dict>
	</dict>
	<key>PlatformInfo</key>
	<dict>
		<key>Generic</key>
		<dict>
			<key>SystemProductName</key>
			<string>iMac20,1</string>
		</dict>
	</dict>
</dict>
</plist>
`

func TestNormalizeAndDefaultGuestLang(t *testing.T) {
	if got := DefaultGuestLang(i18n.ZhCN); got != "zh-Hans:0" {
		t.Fatalf("DefaultGuestLang(zh-CN) = %q, want zh-Hans:0", got)
	}
	if got := DefaultGuestLang(i18n.EnUS); got != "en-US:0" {
		t.Fatalf("DefaultGuestLang(en-US) = %q, want en-US:0", got)
	}
	for _, valid := range []string{"", "zh-Hans:0", "zh-Hans:252", "zh-Hant:0", "en-US:0", "ja-JP:0", "  ko-KR:0 "} {
		if _, err := NormalizeGuestLang(valid); err != nil {
			t.Fatalf("NormalizeGuestLang(%q) unexpected err: %v", valid, err)
		}
	}
	for _, bad := range []string{"zh-Hans", "en_US:0", "zh-Hans:abc", "<script>:0", "a:0"} {
		if _, err := NormalizeGuestLang(bad); err == nil {
			t.Fatalf("NormalizeGuestLang(%q) expected error", bad)
		}
	}
}

func TestSidecarReadWrite(t *testing.T) {
	dir := t.TempDir()
	if got := ReadSavedGuestLang(dir); got != "" {
		t.Fatalf("empty dir ReadSavedGuestLang = %q, want empty", got)
	}
	if err := WriteSavedGuestLang(dir, "zh-Hans:0"); err != nil {
		t.Fatalf("WriteSavedGuestLang: %v", err)
	}
	if got := ReadSavedGuestLang(dir); got != "zh-Hans:0" {
		t.Fatalf("ReadSavedGuestLang = %q, want zh-Hans:0", got)
	}
	if err := WriteSavedGuestLang(dir, ""); err != nil {
		t.Fatalf("clear WriteSavedGuestLang: %v", err)
	}
	if got := ReadSavedGuestLang(dir); got != "" {
		t.Fatalf("after clear ReadSavedGuestLang = %q, want empty", got)
	}
}

func TestReadAndPatchPrevLang(t *testing.T) {
	got, ok := ReadPrevLang([]byte(sampleConfigPlist))
	if !ok || got != "en-US:0" {
		t.Fatalf("ReadPrevLang = (%q, %v), want (en-US:0, true)", got, ok)
	}

	patched, err := PatchPrevLang([]byte(sampleConfigPlist), "zh-Hans:0")
	if err != nil {
		t.Fatalf("PatchPrevLang: %v", err)
	}
	got2, ok2 := ReadPrevLang(patched)
	if !ok2 || got2 != "zh-Hans:0" {
		t.Fatalf("after patch ReadPrevLang = (%q, %v), want (zh-Hans:0, true)", got2, ok2)
	}
	// Comment key and unrelated sections must stay intact.
	if !strings.Contains(string(patched), "<key>#INFO (prev-lang:kbd)</key>\n\t\t\t\t<string>en:252 (ABC), set 656e3a323532</string>") {
		t.Fatalf("#INFO comment key was unexpectedly altered")
	}
	if !strings.Contains(string(patched), "<string>iMac20,1</string>") {
		t.Fatalf("PlatformInfo was unexpectedly altered")
	}

	// Patch to a longer code (zh-Hans:252) and back.
	patched2, err := PatchPrevLang(patched, "zh-Hans:252")
	if err != nil {
		t.Fatalf("PatchPrevLang(zh-Hans:252): %v", err)
	}
	if got3, ok3 := ReadPrevLang(patched2); !ok3 || got3 != "zh-Hans:252" {
		t.Fatalf("after second patch ReadPrevLang = (%q, %v), want (zh-Hans:252, true)", got3, ok3)
	}
}

func TestPatchPrevLangMissingKeyAndDelete(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>NVRAM</key>
	<dict>
		<key>Add</key>
		<dict>
			<key>7C436110-AB2A-4BBB-A880-FE41995C9F82</key>
			<dict>
				<key>boot-args</key>
				<string>keepsyms=1</string>
			</dict>
		</dict>
		<key>Delete</key>
		<dict>
			<key>7C436110-AB2A-4BBB-A880-FE41995C9F82</key>
			<array>
				<string>boot-args</string>
			</array>
		</dict>
	</dict>
</dict>
</plist>
`
	patched, err := PatchPrevLang([]byte(src), "zh-Hans:0")
	if err != nil {
		t.Fatalf("PatchPrevLang missing key: %v", err)
	}
	if got, ok := ReadPrevLang(patched); !ok || got != "zh-Hans:0" {
		t.Fatalf("ReadPrevLang = (%q, %v), want (zh-Hans:0, true)", got, ok)
	}
	if !strings.Contains(string(patched), "<string>prev-lang:kbd</string>") {
		t.Fatalf("expected prev-lang:kbd to be added to NVRAM > Delete array:\n%s", string(patched))
	}
}

// buildSyntheticRawOpenCore creates a minimal GPT + FAT32 raw disk image
// containing EFI/OC/config.plist with the provided payload.
func buildSyntheticRawOpenCore(t *testing.T, configPlist []byte) []byte {
	t.Helper()
	const (
		totalSectors = 256
		espStartLBA  = 34
		reservedSec  = 2
		numFATs      = 2
		fatSectors   = 2
		spc          = 1 // 512-byte clusters, matching reims-util
		rootCluster  = 2
		efiCluster   = 3
		ocCluster    = 4
		cfgCluster   = 5
	)
	img := make([]byte, totalSectors*sectorSize)

	// GPT header at LBA 1.
	gpt := img[sectorSize : 2*sectorSize]
	copy(gpt[:8], "EFI PART")
	binary.LittleEndian.PutUint64(gpt[72:80], 2) // partition table LBA
	binary.LittleEndian.PutUint32(gpt[80:84], 4) // 4 entries
	binary.LittleEndian.PutUint32(gpt[84:88], 128)

	// GPT partition entry 0: EFI System Partition at LBA 34.
	pe := img[2*sectorSize : 2*sectorSize+128]
	copy(pe[:16], gptESPTypeGUID[:])
	binary.LittleEndian.PutUint64(pe[32:40], espStartLBA)
	binary.LittleEndian.PutUint64(pe[40:48], totalSectors-2)

	espOff := espStartLBA * sectorSize
	bpb := img[espOff : espOff+sectorSize]
	binary.LittleEndian.PutUint16(bpb[11:13], sectorSize)
	bpb[13] = spc
	binary.LittleEndian.PutUint16(bpb[14:16], reservedSec)
	bpb[16] = numFATs
	binary.LittleEndian.PutUint32(bpb[32:36], totalSectors-espStartLBA)
	binary.LittleEndian.PutUint32(bpb[36:40], fatSectors)
	binary.LittleEndian.PutUint32(bpb[44:48], rootCluster)
	bpb[510] = 0x55
	bpb[511] = 0xaa

	fatOff := espOff + reservedSec*sectorSize
	dataOff := espOff + (reservedSec+numFATs*fatSectors)*sectorSize
	setFAT := func(c, v uint32) {
		for f := 0; f < numFATs; f++ {
			off := fatOff + f*fatSectors*sectorSize + int(c)*4
			binary.LittleEndian.PutUint32(img[off:off+4], v)
		}
	}
	setFAT(0, 0x0ffffff8)
	setFAT(1, 0x0fffffff)
	setFAT(rootCluster, 0x0fffffff)
	setFAT(efiCluster, 0x0fffffff)
	setFAT(ocCluster, 0x0fffffff)

	clusterOff := func(c uint32) int { return dataOff + int(c-2)*sectorSize }

	// Root dir: "EFI" directory entry -> efiCluster.
	writeDirEntry := func(dirCluster uint32, slot int, name83 string, attr byte, targetCluster, size uint32) {
		e := img[clusterOff(dirCluster)+slot*32 : clusterOff(dirCluster)+(slot+1)*32]
		copy(e[:11], name83)
		e[11] = attr
		binary.LittleEndian.PutUint16(e[20:22], uint16(targetCluster>>16))
		binary.LittleEndian.PutUint16(e[26:28], uint16(targetCluster&0xffff))
		binary.LittleEndian.PutUint32(e[28:32], size)
	}
	writeDirEntry(rootCluster, 0, "EFI        ", 0x10, efiCluster, 0)
	writeDirEntry(efiCluster, 0, "OC         ", 0x10, ocCluster, 0)

	// Write LFN + short entry for "config.plist" in OC dir.
	lfn := img[clusterOff(ocCluster) : clusterOff(ocCluster)+32]
	lfn[0] = 0x41 // single LFN entry
	lfn[11] = 0x0f
	nameRunes := []rune("config.plist")
	lfnOffsets := []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30}
	for i, off := range lfnOffsets {
		var u uint16 = 0xffff
		if i < len(nameRunes) {
			u = uint16(nameRunes[i])
		} else if i == len(nameRunes) {
			u = 0x0000
		}
		binary.LittleEndian.PutUint16(lfn[off:off+2], u)
	}
	writeDirEntry(ocCluster, 1, "CONFIG~1PLI", 0x20, cfgCluster, uint32(len(configPlist)))

	// Write config.plist clusters.
	nClusters := (len(configPlist) + sectorSize - 1) / sectorSize
	for i := 0; i < nClusters; i++ {
		c := uint32(cfgCluster + i)
		if i+1 < nClusters {
			setFAT(c, c+1)
		} else {
			setFAT(c, 0x0fffffff)
		}
		start := i * sectorSize
		end := start + sectorSize
		if end > len(configPlist) {
			end = len(configPlist)
		}
		copy(img[clusterOff(c):clusterOff(c)+sectorSize], configPlist[start:end])
	}
	return img
}

// wrapRawAsQcow2 wraps a small raw disk image (<= 1 MiB) into a valid qcow2 v3
// image with 64 KiB uncompressed COPIED clusters for testing in-place qcow2 writes.
func wrapRawAsQcow2(raw []byte) []byte {
	const (
		cbits = 16
		csize = 1 << cbits // 64 KiB
	)
	numDataClusters := (len(raw) + csize - 1) / csize
	// Cluster 0: header; Cluster 1: L1 table; Cluster 2: L2 table; Cluster 3+: data clusters.
	out := make([]byte, (3+numDataClusters)*csize)
	copy(out[0:4], "QFI\xfb")
	binary.BigEndian.PutUint32(out[4:8], 3) // version 3
	binary.BigEndian.PutUint32(out[20:24], cbits)
	binary.BigEndian.PutUint64(out[24:32], uint64(len(raw)))
	binary.BigEndian.PutUint32(out[36:40], 1)     // l1_size = 1
	binary.BigEndian.PutUint64(out[40:48], csize) // l1_table_offset = cluster 1
	binary.BigEndian.PutUint32(out[100:104], 104) // header_length

	// L1[0] -> L2 at cluster 2, with COPIED bit set.
	binary.BigEndian.PutUint64(out[csize:csize+8], qcow2Copied|uint64(2*csize))
	// L2[i] -> data cluster (3 + i), with COPIED bit set.
	for i := 0; i < numDataClusters; i++ {
		off := 2*csize + i*8
		binary.BigEndian.PutUint64(out[off:off+8], qcow2Copied|uint64((3+i)*csize))
		start := i * csize
		end := start + csize
		if end > len(raw) {
			end = len(raw)
		}
		copy(out[(3+i)*csize:(3+i+1)*csize], raw[start:end])
	}
	return out
}

func TestPatchRawAndQcow2Images(t *testing.T) {
	dir := t.TempDir()
	rawBytes := buildSyntheticRawOpenCore(t, []byte(sampleConfigPlist))

	// 1. Raw image patch (including growing across a 512-byte FAT32 cluster boundary).
	rawPath := filepath.Join(dir, "opencore.img")
	if err := os.WriteFile(rawPath, rawBytes, 0o644); err != nil {
		t.Fatalf("write raw: %v", err)
	}
	if got, err := ReadImagePrevLang(rawPath); err != nil || got != "en-US:0" {
		t.Fatalf("ReadImagePrevLang(raw) = (%q, %v), want (en-US:0, nil)", got, err)
	}
	changed, err := PatchImagePrevLang(context.Background(), rawPath, "zh-Hans:252", "", nil)
	if err != nil || !changed {
		t.Fatalf("PatchImagePrevLang(raw) = (%v, %v), want (true, nil)", changed, err)
	}
	if got, err := ReadImagePrevLang(rawPath); err != nil || got != "zh-Hans:252" {
		t.Fatalf("after patch ReadImagePrevLang(raw) = (%q, %v), want (zh-Hans:252, nil)", got, err)
	}
	// Second patch with same language must be a no-op.
	changed2, err := PatchImagePrevLang(context.Background(), rawPath, "zh-Hans:252", "", nil)
	if err != nil || changed2 {
		t.Fatalf("repeat PatchImagePrevLang(raw) = (%v, %v), want (false, nil)", changed2, err)
	}

	// 2. Qcow2 v3 in-place patch.
	qcowPath := filepath.Join(dir, "opencore.qcow2")
	if err := os.WriteFile(qcowPath, wrapRawAsQcow2(rawBytes), 0o644); err != nil {
		t.Fatalf("write qcow2: %v", err)
	}
	if got, err := ReadImagePrevLang(qcowPath); err != nil || got != "en-US:0" {
		t.Fatalf("ReadImagePrevLang(qcow2) = (%q, %v), want (en-US:0, nil)", got, err)
	}
	changedQ, err := PatchImagePrevLang(context.Background(), qcowPath, "zh-Hans:0", "", nil)
	if err != nil || !changedQ {
		t.Fatalf("PatchImagePrevLang(qcow2) = (%v, %v), want (true, nil)", changedQ, err)
	}
	if got, err := ReadImagePrevLang(qcowPath); err != nil || got != "zh-Hans:0" {
		t.Fatalf("after patch ReadImagePrevLang(qcow2) = (%q, %v), want (zh-Hans:0, nil)", got, err)
	}

	// Verify raw image grows across cluster boundary cleanly when plist sits near 512B boundary.
	padLen := (sectorSize - (len(sampleConfigPlist) % sectorSize)) - 2
	if padLen < 0 {
		padLen += sectorSize
	}
	tightPlist := append([]byte(sampleConfigPlist), bytes.Repeat([]byte(" "), padLen)...)
	tightPath := filepath.Join(dir, "tight.img")
	if err := os.WriteFile(tightPath, buildSyntheticRawOpenCore(t, tightPlist), 0o644); err != nil {
		t.Fatalf("write tight raw: %v", err)
	}
	if changed, err := PatchImagePrevLang(context.Background(), tightPath, "zh-Hans:252", "", nil); err != nil || !changed {
		t.Fatalf("PatchImagePrevLang(tight raw growing across cluster) = (%v, %v)", changed, err)
	}
	if got, err := ReadImagePrevLang(tightPath); err != nil || got != "zh-Hans:252" {
		t.Fatalf("after grow ReadImagePrevLang = (%q, %v), want (zh-Hans:252, nil)", got, err)
	}
}

func TestPatchRealOpenCoreCopy(t *testing.T) {
	src := os.Getenv("REIMS_GO_TEST_OPENCORE")
	if src == "" {
		t.Skip("set REIMS_GO_TEST_OPENCORE to test against a temporary copy of a real opencore.qcow2")
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	cp := filepath.Join(t.TempDir(), "opencore.qcow2")
	if err := os.WriteFile(cp, raw, 0o644); err != nil {
		t.Fatalf("write copy: %v", err)
	}
	origLang, err := ReadImagePrevLang(cp)
	if err != nil {
		t.Fatalf("ReadImagePrevLang(orig): %v", err)
	}
	t.Logf("original prev-lang:kbd = %q", origLang)

	for _, target := range []string{"zh-Hans:0", "zh-Hans:252", "en-US:0"} {
		changed, err := PatchImagePrevLang(context.Background(), cp, target, os.Getenv("REIMS_GO_TEST_QEMU_IMG"), nil)
		if err != nil {
			t.Fatalf("PatchImagePrevLang(%s): %v", target, err)
		}
		got, err := ReadImagePrevLang(cp)
		if err != nil || got != target {
			t.Fatalf("after patch(%s) ReadImagePrevLang = (%q, %v), changed=%v", target, got, err, changed)
		}
		// Ensure the patched plist still parses as valid XML and preserves PlatformInfo.
		cfg, err := ReadConfigPlist(cp)
		if err != nil {
			t.Fatalf("ReadConfigPlist after %s: %v", target, err)
		}
		if _, err := parsePlistTree(cfg); err != nil {
			t.Fatalf("patched plist invalid XML after %s: %v", target, err)
		}
		if !strings.Contains(string(cfg), "<key>PlatformInfo</key>") || !strings.Contains(string(cfg), "<key>Kernel</key>") {
			t.Fatalf("patched plist missing PlatformInfo/Kernel after %s", target)
		}
	}
}

func TestSMBIOSWeekLookupAndMLBChecksumValidation(t *testing.T) {
	if strings.Contains(smbiosWeekLookup, "S") {
		t.Fatalf("smbiosWeekLookup must not contain 'S': %q", smbiosWeekLookup)
	}
	spec := lookupSMBIOSModel("iMac20,1")
	for week := 23; week <= 26; week++ {
		serial, err := formatAppleSerial(spec, 2021, week, 123)
		if err != nil {
			t.Fatalf("formatAppleSerial week %d: %v", week, err)
		}
		if _, err := generateMLBForSerial(spec, serial); err != nil {
			t.Fatalf("generateMLBForSerial(%s week %d): %v", serial, week, err)
		}
	}
	id, err := GenerateSMBIOS("iMac20,1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizeAndValidateSMBIOS(id); err != nil {
		t.Fatalf("valid generated SMBIOS failed validation: %v", err)
	}
	bad := id
	last := bad.MLB[len(bad.MLB)-1]
	if last == '0' {
		bad.MLB = bad.MLB[:len(bad.MLB)-1] + "1"
	} else {
		bad.MLB = bad.MLB[:len(bad.MLB)-1] + "0"
	}
	if _, err := NormalizeAndValidateSMBIOS(bad); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected MLB checksum rejection, got %v", err)
	}
}
