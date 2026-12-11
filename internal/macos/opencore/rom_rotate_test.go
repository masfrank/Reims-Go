package opencore

import (
	"context"
	"encoding/base64"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateAndNormalizeROM(t *testing.T) {
	rom, err := GenerateROM()
	if err != nil {
		t.Fatalf("GenerateROM: %v", err)
	}
	raw, canon, err := NormalizeROM(strings.ToLower(rom))
	if err != nil {
		t.Fatalf("NormalizeROM(%q): %v", rom, err)
	}
	if len(raw) != 6 || canon != rom {
		t.Fatalf("raw=%x canon=%q want %q", raw, canon, rom)
	}
	hw := net.HardwareAddr(raw)
	if hw[0]&1 != 0 || hw[0]&2 == 0 {
		t.Fatalf("ROM %s must be locally administered unicast", canon)
	}
	if _, _, err := NormalizeROM("01:00:5e:00:00:01"); err == nil {
		t.Fatal("expected multicast MAC rejection")
	}
}

func TestPatchSMBIOSWithROMReplacesAndInserts(t *testing.T) {
	const samplePlist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>PlatformInfo</key>
	<dict>
		<key>Generic</key>
		<dict>
			<key>MLB</key>
			<string>C0200000000000001</string>
			<key>ROM</key>
			<data>UlQAEljq</data>
			<key>SystemProductName</key>
			<string>iMac20,1</string>
			<key>SystemSerialNumber</key>
			<string>C02D40VEPN5T</string>
			<key>SystemUUID</key>
			<string>11111111-2222-4333-8444-555555555555</string>
		</dict>
	</dict>
</dict>
</plist>`

	next, err := GenerateSMBIOS("iMac20,1")
	if err != nil {
		t.Fatal(err)
	}
	rom, err := GenerateROM()
	if err != nil {
		t.Fatal(err)
	}
	next.ROM = rom

	patched, err := PatchSMBIOSWithROM([]byte(samplePlist), next)
	if err != nil {
		t.Fatalf("PatchSMBIOSWithROM: %v", err)
	}
	after, ok := ReadSMBIOS(patched)
	if !ok {
		t.Fatal("ReadSMBIOS after PatchSMBIOSWithROM failed")
	}
	if after.Serial != next.Serial || after.MLB != next.MLB || after.UUID != next.UUID || after.ROM != rom {
		t.Fatalf("after = %+v, want %+v", after, next)
	}
	if _, _, err := NormalizeROM(after.ROM); err != nil {
		t.Fatalf("normalized after.ROM failed: %v", err)
	}

	// Verify insertion when ROM key is absent.
	noROM := strings.ReplaceAll(samplePlist, "\t\t\t<key>ROM</key>\n\t\t\t<data>UlQAEljq</data>\n", "")
	inserted, err := PatchSMBIOSWithROM([]byte(noROM), next)
	if err != nil {
		t.Fatalf("PatchSMBIOSWithROM insert: %v", err)
	}
	raw, _, _ := NormalizeROM(rom)
	if !strings.Contains(string(inserted), "<data>"+base64.StdEncoding.EncodeToString(raw)+"</data>") {
		t.Fatalf("inserted plist missing encoded ROM")
	}
}

func TestSavedSMBIOSSidecarReplayAndROMOUIFilter(t *testing.T) {
	for i := 0; i < 64; i++ {
		rom, err := GenerateROM()
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := NormalizeROM(rom)
		if err != nil {
			t.Fatal(err)
		}
		if blockedVirtualROMOUIs[[3]byte{raw[0], raw[1], raw[2]}] {
			t.Fatalf("GenerateROM emitted blocked OUI: %s", rom)
		}
		if (raw[3] == 0 && raw[4] == 0 && raw[5] == 0) || (raw[3] == 0xff && raw[4] == 0xff && raw[5] == 0xff) {
			t.Fatalf("GenerateROM emitted degenerate tail: %s", rom)
		}
	}

	dir := t.TempDir()
	rawImg := buildSyntheticRawOpenCore(t, []byte(sampleConfigPlist))
	ocPath := filepath.Join(dir, "opencore.img")
	if err := os.WriteFile(ocPath, rawImg, 0o644); err != nil {
		t.Fatal(err)
	}
	saved, err := GenerateSMBIOS("iMac20,1")
	if err != nil {
		t.Fatal(err)
	}
	saved.ROM, err = GenerateROM()
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSavedSMBIOS(dir, saved); err != nil {
		t.Fatalf("WriteSavedSMBIOS: %v", err)
	}
	loaded, ok := ReadSavedSMBIOS(dir)
	if !ok || loaded.Serial != saved.Serial || loaded.MLB != saved.MLB || loaded.UUID != saved.UUID || loaded.ROM != saved.ROM {
		t.Fatalf("ReadSavedSMBIOS = (%+v, %v), want %+v", loaded, ok, saved)
	}
	changed, err := ReplaySavedSMBIOS(context.Background(), dir, "", nil)
	if err != nil || !changed {
		t.Fatalf("ReplaySavedSMBIOS = (%v, %v), want (true, nil)", changed, err)
	}
	after, err := ReadImageSMBIOS(ocPath)
	if err != nil || after.Serial != saved.Serial || after.ROM != saved.ROM {
		t.Fatalf("ReadImageSMBIOS after replay = (%+v, %v)", after, err)
	}
}
