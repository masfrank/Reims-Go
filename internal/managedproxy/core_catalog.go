package managedproxy

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/atomicfile"
	"github.com/Nwflower/reims-go/internal/fetch"
)

const (
	// CoreVersion pins the bundled/on-demand Mihomo core release matching Claude-Cage.
	CoreVersion       = "v1.19.33"
	CoreRepo          = "https://github.com/MetaCubeX/mihomo"
	CoreLicenseURL    = "https://raw.githubusercontent.com/MetaCubeX/mihomo/" + CoreVersion + "/LICENSE"
	CoreLicenseSHA256 = "3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986"
	CoreSourceURL     = CoreRepo + "/archive/refs/tags/" + CoreVersion + ".tar.gz"
	maxCoreArchive    = 128 << 20
	maxCoreBinary     = 128 << 20
)

// CoreAsset describes a pinned Mihomo release archive and SHA-256 digest.
type CoreAsset struct {
	Platform string `json:"platform"`
	File     string `json:"file"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
}

// CoreMeta persists metadata alongside the downloaded Mihomo executable.
type CoreMeta struct {
	Version         string `json:"version"`
	Asset           string `json:"asset"`
	SHA256          string `json:"sha256"`
	DetectedVersion string `json:"detected_version,omitempty"`
	UpdatedAt       string `json:"updated_at"`
}

var coreAssetChecksums = map[string]struct{ file, sha256 string }{
	"windows-amd64": {
		file:   "mihomo-windows-amd64-compatible-" + CoreVersion + ".zip",
		sha256: "7aaf636a4f2172dcd8ec34ac4f52797b059195e5afd6409508c963e545f8864d",
	},
	"darwin-arm64": {
		file:   "mihomo-darwin-arm64-" + CoreVersion + ".gz",
		sha256: "060b64b0f2c9a310831db0fe4adb2878de67bfa606c311813c1f13966aa504b6",
	},
	"darwin-amd64": {
		file:   "mihomo-darwin-amd64-compatible-" + CoreVersion + ".gz",
		sha256: "eefe967b74312f70b64efa0dfa54929d00c7af8e94416e1b12df09863a40f35b",
	},
	"linux-amd64": {
		file:   "mihomo-linux-amd64-compatible-" + CoreVersion + ".gz",
		sha256: "386508bfb1c72c43b6a0eda73708ecdce82546581b0ebcb16366c53757c622b6",
	},
	"linux-arm64": {
		file:   "mihomo-linux-arm64-" + CoreVersion + ".gz",
		sha256: "ba408b317080ee265c46cb923a40018c1b82cbd708551cdd46a1e3e307396187",
	},
}

var runCoreVersion = func(ctx context.Context, binPath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "-v")
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("mihomo -v failed: %w", err)
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	return line, nil
}

func coreExecutableName() string {
	if runtime.GOOS == "windows" {
		return "mihomo.exe"
	}
	return "mihomo"
}

// CoreInstallDir returns the managed proxy-core storage directory under dataRoot.
func CoreInstallDir(dataRoot string) string {
	return filepath.Join(dataRoot, "proxy-core")
}

// CoreBinaryPath returns the canonical installed path of the managed Mihomo core.
func CoreBinaryPath(dataRoot string) string {
	return filepath.Join(CoreInstallDir(dataRoot), coreExecutableName())
}

// CoreAssetForCurrentPlatform returns the pinned Mihomo download asset for this OS/arch.
func CoreAssetForCurrentPlatform() (CoreAsset, error) {
	platform := runtime.GOOS + "-" + runtime.GOARCH
	spec, ok := coreAssetChecksums[platform]
	if !ok {
		return CoreAsset{}, fmt.Errorf("unsupported platform %s for built-in mihomo core", platform)
	}
	return CoreAsset{
		Platform: platform,
		File:     spec.file,
		URL:      fmt.Sprintf("%s/releases/download/%s/%s", CoreRepo, CoreVersion, spec.file),
		SHA256:   spec.sha256,
	}, nil
}

// CorePath resolves the Mihomo binary inside the data root or alongside the
// application executable. It never searches system PATH.
func CorePath(dataRoot string) (string, error) {
	name := coreExecutableName()
	var candidates []string
	if strings.TrimSpace(dataRoot) != "" {
		candidates = append(candidates, CoreBinaryPath(dataRoot))
	}
	if exe, err := os.Executable(); err == nil {
		if runtime.GOOS != "windows" {
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
		}
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, name),
			filepath.Join(dir, "..", "proxy-core", name),
		)
	}
	for _, p := range candidates {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS == "windows" || st.Mode()&0o111 != 0 {
			return filepath.Clean(p), nil
		}
	}
	return "", fmt.Errorf("未检测到内置 Mihomo 内核 (%s)，请先点击“自动下载 Mihomo 内核 (%s)”", name, CoreVersion)
}

// ReadCoreMeta loads persisted metadata for the downloaded core, if present.
func ReadCoreMeta(dataRoot string) (CoreMeta, bool) {
	if strings.TrimSpace(dataRoot) == "" {
		return CoreMeta{}, false
	}
	raw, err := os.ReadFile(filepath.Join(CoreInstallDir(dataRoot), "core-meta.json"))
	if err != nil {
		return CoreMeta{}, false
	}
	var meta CoreMeta
	if json.Unmarshal(raw, &meta) != nil {
		return CoreMeta{}, false
	}
	return meta, true
}

// DownloadCore downloads, verifies (SHA-256), extracts, and installs the pinned
// Mihomo release binary into <dataRoot>/proxy-core/.
func DownloadCore(ctx context.Context, dataRoot string, client *http.Client, onProgress fetch.Progress) (CoreMeta, error) {
	asset, err := CoreAssetForCurrentPlatform()
	if err != nil {
		return CoreMeta{}, err
	}
	return downloadCoreWithSpec(ctx, dataRoot, client, asset, CoreLicenseURL, CoreLicenseSHA256, onProgress)
}

func downloadCoreWithSpec(
	ctx context.Context,
	dataRoot string,
	client *http.Client,
	asset CoreAsset,
	licenseURL, licenseSHA string,
	onProgress fetch.Progress,
) (CoreMeta, error) {
	if strings.TrimSpace(dataRoot) == "" {
		return CoreMeta{}, errors.New("data root directory is required")
	}
	installDir := CoreInstallDir(dataRoot)
	cacheDir := filepath.Join(dataRoot, "cache")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return CoreMeta{}, err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return CoreMeta{}, err
	}
	archivePath := filepath.Join(cacheDir, asset.File)
	opts := fetch.ResumeOptions{MaxBytes: maxCoreArchive, StallTimeout: 30 * time.Second}
	if _, err := fetch.ResumeDirect(ctx, client, asset.URL, archivePath, 0, asset.SHA256, onProgress, opts); err != nil {
		return CoreMeta{}, fmt.Errorf("下载 Mihomo 内核失败: %w", err)
	}
	binBytes, err := extractCoreBinary(archivePath, asset.File)
	if err != nil {
		return CoreMeta{}, err
	}
	destPath := CoreBinaryPath(dataRoot)
	stagedPath := destPath + ".staging"
	if err := atomicfile.Write(stagedPath, binBytes, 0o755); err != nil {
		return CoreMeta{}, fmt.Errorf("写入 Mihomo 暂存内核失败: %w", err)
	}
	defer func() { _ = os.Remove(stagedPath) }()
	detected, err := runCoreVersion(ctx, stagedPath)
	if err != nil {
		return CoreMeta{}, fmt.Errorf("Mihomo 内核校验启动失败: %w", err)
	}
	if err := atomicfile.Write(destPath, binBytes, 0o755); err != nil {
		return CoreMeta{}, fmt.Errorf("写入 Mihomo 内核失败: %w", err)
	}
	if licenseURL != "" && licenseSHA != "" {
		licenseCache := filepath.Join(cacheDir, "mihomo-"+CoreVersion+".LICENSE")
		if path, err := fetch.ResumeDirect(ctx, client, licenseURL, licenseCache, 0, licenseSHA, nil, fetch.ResumeOptions{MaxBytes: 1 << 20, StallTimeout: 15 * time.Second}); err == nil {
			if raw, rerr := os.ReadFile(path); rerr == nil {
				if werr := atomicfile.Write(filepath.Join(installDir, "LICENSE"), raw, 0o644); werr != nil {
					return CoreMeta{}, fmt.Errorf("写入 Mihomo 许可证失败: %w", werr)
				}
			}
		}
	}
	notice := fmt.Sprintf(
		"Mihomo %s, managed on-demand external executable.\nUpstream: %s\nSource: %s\nLicense: GPL-3.0 (%s)\nArchive: %s\nSHA-256: %s\n",
		CoreVersion, CoreRepo, CoreSourceURL, CoreLicenseURL, asset.File, asset.SHA256,
	)
	if err := atomicfile.Write(filepath.Join(installDir, "NOTICE"), []byte(notice), 0o644); err != nil {
		return CoreMeta{}, err
	}
	meta := CoreMeta{
		Version:         CoreVersion,
		Asset:           asset.File,
		SHA256:          asset.SHA256,
		DetectedVersion: detected,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	if err := atomicfile.WriteJSON(filepath.Join(installDir, "core-meta.json"), meta, 0o644); err != nil {
		return CoreMeta{}, err
	}
	return meta, nil
}

func extractCoreBinary(archivePath, assetName string) ([]byte, error) {
	lower := strings.ToLower(assetName)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZipExecutable(archivePath)
	case strings.HasSuffix(lower, ".gz"):
		return extractGzipBinary(archivePath)
	default:
		return nil, fmt.Errorf("unsupported core archive format: %s", assetName)
	}
}

func extractZipExecutable(archivePath string) ([]byte, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, fmt.Errorf("打开 Mihomo 压缩包失败: %w", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(f.Name), ".exe") {
			continue
		}
		if f.UncompressedSize64 > maxCoreBinary {
			return nil, fmt.Errorf("mihomo executable exceeds %d byte limit", maxCoreBinary)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxCoreBinary+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxCoreBinary {
			return nil, fmt.Errorf("mihomo executable exceeds %d byte limit", maxCoreBinary)
		}
		return data, nil
	}
	return nil, errors.New("压缩包中未找到 mihomo 可执行文件")
}

func extractGzipBinary(archivePath string) ([]byte, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("解压 Mihomo 失败: %w", err)
	}
	defer gz.Close()
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.LimitReader(gz, maxCoreBinary+1)); err != nil {
		return nil, err
	}
	if int64(buf.Len()) > maxCoreBinary {
		return nil, fmt.Errorf("mihomo binary exceeds %d byte limit", maxCoreBinary)
	}
	return buf.Bytes(), nil
}
