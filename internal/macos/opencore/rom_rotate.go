package opencore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// SMBIOSSidecarFile stores the VM's persisted SMBIOS/ROM identity so OpenCore
// rebuilds (`update-opencore`) replay rotated hardware values without reverting.
const SMBIOSSidecarFile = ".reims-go-smbios.json"

var blockedVirtualROMOUIs = map[[3]byte]bool{
	{0x52, 0x54, 0x00}: true, // QEMU SLIRP / KVM
	{0x02, 0x00, 0x00}: true, // Generic dummy zero-tail LAA
	{0x00, 0x50, 0x56}: true, // VMware
	{0x00, 0x0C, 0x29}: true, // VMware
	{0x08, 0x00, 0x27}: true, // VirtualBox
	{0x00, 0x15, 0x5D}: true, // Hyper-V
	{0x06, 0x8A, 0x4C}: true, // Reims ProxyBridge virtual gateway OUI
}

// GenerateROM creates a cryptographically random 6-byte locally administered
// unicast MAC address formatted as uppercase hex (XX:XX:XX:XX:XX:XX).
func GenerateROM() (string, error) {
	var b [6]byte
	for attempt := 0; attempt < 64; attempt++ {
		if _, err := rand.Read(b[:]); err != nil {
			return "", fmt.Errorf("generate ROM: %w", err)
		}
		b[0] = (b[0] & 0xfe) | 0x02
		if blockedVirtualROMOUIs[[3]byte{b[0], b[1], b[2]}] {
			continue
		}
		if (b[3] == 0 && b[4] == 0 && b[5] == 0) || (b[3] == 0xff && b[4] == 0xff && b[5] == 0xff) {
			continue
		}
		return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", b[0], b[1], b[2], b[3], b[4], b[5]), nil
	}
	return "", errors.New("generate ROM: exhausted attempts")
}

// NormalizeROM validates a 6-byte unicast MAC/ROM string and returns its raw
// 6 bytes alongside canonical uppercase colon notation.
func NormalizeROM(rom string) ([]byte, string, error) {
	hw, err := net.ParseMAC(strings.TrimSpace(rom))
	if err != nil || len(hw) != 6 || hw[0]&1 != 0 {
		return nil, "", fmt.Errorf("invalid OpenCore ROM / unicast MAC address %q", rom)
	}
	canon := fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", hw[0], hw[1], hw[2], hw[3], hw[4], hw[5])
	return []byte(hw), canon, nil
}

// PatchSMBIOSWithROM updates SystemSerialNumber, MLB, SystemUUID (and optional
// SystemProductName) just like PatchSMBIOS, and also replaces or inserts
// PlatformInfo > Generic > ROM when in.ROM is non-empty.
func PatchSMBIOSWithROM(src []byte, in SMBIOSIdentity) ([]byte, error) {
	patched, err := PatchSMBIOS(src, in)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.ROM) == "" {
		return patched, nil
	}
	rawROM, _, err := NormalizeROM(in.ROM)
	if err != nil {
		return nil, err
	}
	root, err := parsePlistTree(patched)
	if err != nil {
		return nil, err
	}
	gen := findPlatformGenericDict(root)
	if gen == nil {
		return nil, errors.New("config.plist missing PlatformInfo > Generic")
	}
	b64 := base64.StdEncoding.EncodeToString(rawROM)
	dataTag := fmt.Sprintf("<data>%s</data>", b64)
	if keyEl, valEl := dictLookup(gen, "ROM"); keyEl != nil && valEl != nil {
		return applyBytePatches(patched, []bytePatch{{
			start: valEl.start,
			end:   valEl.end,
			repl:  []byte(dataTag),
		}}), nil
	}

	nl := "\n"
	if bytes.Contains(patched, []byte("\r\n")) {
		nl = "\r\n"
	}
	closeIndent := lineIndent(patched, gen.contentEnd)
	entryIndent := closeIndent + "\t"
	if len(gen.children) > 0 {
		entryIndent = lineIndent(patched, gen.children[0].start)
	}
	insert := fmt.Sprintf("%s<key>ROM</key>%s%s%s%s", entryIndent, nl, entryIndent, dataTag, nl)
	insertPos := gen.contentEnd
	for insertPos > gen.contentStart && (patched[insertPos-1] == ' ' || patched[insertPos-1] == '\t') {
		insertPos--
	}
	return applyBytePatches(patched, []bytePatch{{
		start: insertPos,
		end:   gen.contentEnd,
		repl:  []byte(insert + closeIndent),
	}}), nil
}

// PatchImageSMBIOSWithROM updates PlatformInfo > Generic SMBIOS fields and
// linked ROM inside imagePath while keeping kexts and unrelated keys intact.
func PatchImageSMBIOSWithROM(ctx context.Context, imagePath string, id SMBIOSIdentity, qemuImgPath string, env []string) (bool, error) {
	norm, err := NormalizeAndValidateSMBIOS(id)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(id.ROM) != "" {
		_, canonROM, err := NormalizeROM(id.ROM)
		if err != nil {
			return false, err
		}
		norm.ROM = canonROM
	}
	return patchImageConfigPlist(ctx, imagePath, qemuImgPath, env, func(orig []byte) ([]byte, bool, error) {
		if cur, ok := ReadSMBIOS(orig); ok {
			sameModel := norm.Model == "" || cur.Model == norm.Model
			sameROM := norm.ROM == "" || strings.EqualFold(cur.ROM, norm.ROM)
			if sameModel && sameROM && cur.Serial == norm.Serial && cur.MLB == norm.MLB && cur.UUID == norm.UUID {
				return nil, false, nil
			}
		}
		patched, err := PatchSMBIOSWithROM(orig, norm)
		if err != nil {
			return nil, false, err
		}
		return patched, true, nil
	})
}

// ReadSavedSMBIOS reads the persisted SMBIOS/ROM sidecar from vmDir.
func ReadSavedSMBIOS(vmDir string) (SMBIOSIdentity, bool) {
	if strings.TrimSpace(vmDir) == "" {
		return SMBIOSIdentity{}, false
	}
	raw, err := os.ReadFile(filepath.Join(vmDir, SMBIOSSidecarFile))
	if err != nil {
		return SMBIOSIdentity{}, false
	}
	var id SMBIOSIdentity
	if err := json.Unmarshal(raw, &id); err != nil {
		return SMBIOSIdentity{}, false
	}
	norm, err := NormalizeAndValidateSMBIOS(id)
	if err != nil {
		return SMBIOSIdentity{}, false
	}
	if strings.TrimSpace(id.ROM) != "" {
		if _, canonROM, err := NormalizeROM(id.ROM); err == nil {
			norm.ROM = canonROM
		}
	}
	return norm, true
}

// WriteSavedSMBIOS persists validated SMBIOS/ROM identity into vmDir so
// update-opencore rebuilds replay it cleanly without reverting hardware IDs.
func WriteSavedSMBIOS(vmDir string, id SMBIOSIdentity) error {
	if strings.TrimSpace(vmDir) == "" {
		return errors.New("vm directory is empty")
	}
	norm, err := NormalizeAndValidateSMBIOS(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(id.ROM) != "" {
		_, canonROM, err := NormalizeROM(id.ROM)
		if err != nil {
			return err
		}
		norm.ROM = canonROM
	}
	raw, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(vmDir, SMBIOSSidecarFile), raw, 0o600)
}

// ReplaySavedSMBIOS re-applies any saved SMBIOS/ROM sidecar into vmDir's OpenCore image.
func ReplaySavedSMBIOS(ctx context.Context, vmDir, qemuImgPath string, env []string) (bool, error) {
	saved, ok := ReadSavedSMBIOS(vmDir)
	if !ok {
		return false, nil
	}
	ocPath := ResolveOpenCorePath(vmDir)
	if ocPath == "" {
		return false, nil
	}
	if saved.ROM != "" {
		return PatchImageSMBIOSWithROM(ctx, ocPath, saved, qemuImgPath, env)
	}
	return PatchImageSMBIOS(ctx, ocPath, saved, qemuImgPath, env)
}
