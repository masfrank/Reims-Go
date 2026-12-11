package guesttools

import (
	"archive/tar"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	MinClipboardMaxFileMB        = 1
	MaxClipboardMaxFileMB        = 512
	DefaultClipboardMaxFileBytes = 128 << 20
	maxClipboardArchiveEntries   = 2000
	maxRetainedClipboardBatches  = 3
	clipboardBatchMaxAge         = 30 * time.Minute
	clipboardUploadTimeout       = 2 * time.Minute
	clipboardBatchPrefix         = "clip-"
	dropFilesHeaderSize          = 20
	maxDropFilesBytes            = 1 << 20
)

var (
	errClipArchiveTooLarge = errors.New("clipboard file archive exceeds limit")
	errClipArchiveInvalid  = errors.New("invalid clipboard file archive")
)

type clipboardFileWriter interface {
	writeClipboard(ClipPayload, *uint32) (uint32, error)
}

type clipGuestBatch struct {
	vmKey     string
	dir       string
	createdAt time.Time
}

// The server mutex protects staging configuration and retained batches.
// uploadMu limits temporary upload storage to one transfer at a time.
type clipFileStaging struct {
	dir          string
	epoch        uint64
	uploadVM     string
	cancelUpload func()
	batches      []clipGuestBatch
	cleanup      []string
	uploadMu     sync.Mutex
}

func (s *Server) SetClipStagingDir(dir string) {
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	s.mu.Lock()
	if s.clipFileStaging.dir != dir {
		s.clearAllClipFilesLocked()
		s.clipFileStaging.dir = dir
	}
	s.mu.Unlock()
	s.cleanupClipFiles()
}

func (s *Server) clipboardFileUploadsAvailableLocked() bool {
	_, writable := s.clip.(clipboardFileWriter)
	return writable && filepath.IsAbs(s.clipFileStaging.dir)
}

func clipBatchOwnsPath(dir, file string) bool {
	rel, err := filepath.Rel(dir, file)
	return err == nil && filepath.IsLocal(rel)
}

func clipBatchOwnsFiles(dir string, paths []string) bool {
	return slices.ContainsFunc(paths, func(file string) bool { return clipBatchOwnsPath(dir, file) })
}

func (s *Server) isStagedClipboardFiles(files []string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clipFileStaging.dir != "" && clipBatchOwnsFiles(s.clipFileStaging.dir, files)
}

func (s *Server) clearVMClipFilesLocked(vmKey string) {
	if s.clipFileStaging.uploadVM == vmKey {
		s.clipFileStaging.invalidateUpload()
	}
	s.removeClipBatchesLocked(func(batch clipGuestBatch) bool { return batch.vmKey == vmKey }, true)
}

func (s *Server) clearAllClipFilesLocked() {
	s.clipFileStaging.invalidateUpload()
	s.removeClipBatchesLocked(func(clipGuestBatch) bool { return true }, true)
}

func (staging *clipFileStaging) invalidateUpload() {
	staging.epoch++
	if staging.cancelUpload != nil {
		staging.cancelUpload()
	}
}

func (s *Server) removeClipBatchesLocked(remove func(clipGuestBatch) bool, clearClipboard bool) {
	staging := &s.clipFileStaging
	if clearClipboard && slices.ContainsFunc(staging.batches, remove) {
		if writer, ok := s.clip.(clipboardFileWriter); ok {
			payload, seq, err := s.readClipboardState(false, true)
			ownedClipboard := err == nil && payload.Kind == ClipFiles && len(payload.Files) > 0 &&
				slices.ContainsFunc(staging.batches, func(batch clipGuestBatch) bool {
					return remove(batch) && !slices.ContainsFunc(payload.Files, func(file string) bool {
						return !clipBatchOwnsPath(batch.dir, file)
					})
				})
			if ownedClipboard {
				_, err = writer.writeClipboard(ClipPayload{}, &seq)
				if err != nil && !errors.Is(err, errClipboardConflict) {
					log.Print("Could not clear staged files from the host clipboard")
				}
			}
		}
	}
	staging.batches = slices.DeleteFunc(staging.batches, func(batch clipGuestBatch) bool {
		if !remove(batch) {
			return false
		}
		staging.cleanup = append(staging.cleanup, batch.dir)
		return true
	})
}

func removeClipDirectory(dir string) error {
	if !filepath.IsAbs(dir) || !strings.HasPrefix(filepath.Base(dir), clipboardBatchPrefix) {
		return errors.New("invalid clipboard staging directory")
	}
	root, err := os.OpenRoot(filepath.Dir(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Base(dir))
}

func (s *Server) cleanupClipFiles() {
	s.mu.Lock()
	dirs := s.clipFileStaging.cleanup
	s.clipFileStaging.cleanup = nil
	s.mu.Unlock()
	for _, dir := range dirs {
		if err := removeClipDirectory(dir); err != nil {
			log.Print("Could not remove a staged clipboard directory")
			s.mu.Lock()
			s.clipFileStaging.cleanup = append(s.clipFileStaging.cleanup, dir)
			s.mu.Unlock()
		}
	}
}

func (s *Server) pruneExpiredClipStaging(now time.Time) {
	s.mu.Lock()
	expired := func(batch clipGuestBatch) bool { return now.Sub(batch.createdAt) >= clipboardBatchMaxAge }
	if slices.ContainsFunc(s.clipFileStaging.batches, expired) {
		if payload, _, err := s.readClipboardState(false, true); err == nil {
			s.removeClipBatchesLocked(func(batch clipGuestBatch) bool {
				return expired(batch) && !clipBatchOwnsFiles(batch.dir, payload.Files)
			}, false)
		}
	}
	s.mu.Unlock()
	s.cleanupClipFiles()
}

func encodeHDropBytes(paths []string) ([]byte, error) {
	if len(paths) == 0 || len(paths) > MaxClipboardFiles {
		return nil, errors.New("invalid clipboard file count")
	}
	raw := make([]byte, dropFilesHeaderSize)
	binary.LittleEndian.PutUint32(raw, dropFilesHeaderSize)
	binary.LittleEndian.PutUint32(raw[16:], 1) // UTF-16LE
	for _, name := range paths {
		if !filepath.IsAbs(name) || strings.ContainsRune(name, 0) || len(name) >= maxDropFilesBytes {
			return nil, errors.New("invalid clipboard file path")
		}
		words := utf16.Encode([]rune(name))
		if len(raw)+(len(words)+2)*2 > maxDropFilesBytes {
			return nil, errors.New("clipboard file paths exceed size limit")
		}
		for _, word := range words {
			raw = binary.LittleEndian.AppendUint16(raw, word)
		}
		raw = append(raw, 0, 0)
	}
	return append(raw, 0, 0), nil
}

func sanitizeClipArchiveName(name string) (string, error) {
	if name == "" || name == "." || name == ".." || !utf8.ValidString(name) ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errClipArchiveInvalid
	}
	safe := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	safe = strings.TrimRight(safe, ". ")
	if safe == "" {
		safe = "_"
	}
	stem, _, _ := strings.Cut(safe, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		safe = "_" + safe
	}
	if !filepath.IsLocal(safe) || len(utf16.Encode([]rune(safe))) > 240 {
		return "", errClipArchiveInvalid
	}
	return safe, nil
}

type clipArchiveNode struct {
	rel      string
	dir      bool
	explicit bool
	modTime  time.Time
}

type clipArchive struct {
	root      *os.Root
	bySource  map[string]*clipArchiveNode
	all       []*clipArchiveNode
	usedNames map[string]bool
	topNames  []string
}

func (a *clipArchive) addPath(raw string, isDir bool, mod time.Time) (*clipArchiveNode, error) {
	if strings.ContainsAny(raw, "\x00\\") || strings.HasPrefix(raw, "/") {
		return nil, errClipArchiveInvalid
	}
	for strings.HasPrefix(raw, "./") {
		raw = strings.TrimPrefix(raw, "./")
	}
	if raw == "." || raw == "" {
		if isDir {
			return nil, nil
		}
		return nil, errClipArchiveInvalid
	}
	parts := strings.Split(strings.TrimSuffix(raw, "/"), "/")
	if len(parts) > maxClipboardArchiveDepth {
		return nil, errClipArchiveInvalid
	}
	var parent string
	for i, part := range parts {
		name, err := sanitizeClipArchiveName(part)
		if err != nil {
			return nil, err
		}
		// Skip Finder metadata at every depth, including metadata directories.
		if part == ".DS_Store" || strings.HasPrefix(part, "._") {
			return nil, nil
		}
		// Key children by the allocated parent path so that duplicate directory
		// roots in two consecutive tar trees cannot share descendants.
		src := path.Join(parent, part)
		last := i == len(parts)-1
		wantDir := !last || isDir
		existing := a.bySource[src]
		if existing != nil && wantDir && existing.dir {
			if last && !existing.explicit {
				existing.explicit, existing.modTime = true, mod
				return existing, nil
			}
			if !last {
				parent = existing.rel
				continue
			}
			// A second explicit directory header starts a distinct tree with
			// the same source name. Subsequent children attach to the new alias.
		}
		if len(a.all) >= maxClipboardArchiveEntries || (i == 0 && len(a.topNames) >= MaxClipboardFiles) {
			return nil, errClipArchiveTooLarge
		}
		rel := path.Join(parent, name)
		if a.usedNames[strings.ToUpper(rel)] {
			ext := ""
			if !wantDir && path.Ext(name) != name {
				ext = path.Ext(name)
			}
			stem := strings.TrimSuffix(name, ext)
			for n := 2; a.usedNames[strings.ToUpper(rel)]; n++ {
				rel = path.Join(parent, fmt.Sprintf("%s (%d)%s", stem, n, ext))
			}
		}
		a.usedNames[strings.ToUpper(rel)] = true
		node := &clipArchiveNode{rel: rel, dir: wantDir, explicit: last}
		if last {
			node.modTime = mod
		}
		if existing == nil || wantDir {
			a.bySource[src] = node
		}
		a.all = append(a.all, node)
		if i == 0 {
			a.topNames = append(a.topNames, rel)
		}
		if node.dir {
			if err := a.root.Mkdir(rel, 0o700); err != nil {
				return nil, err
			}
		}
		parent = rel
		if last {
			return node, nil
		}
	}
	return nil, errClipArchiveInvalid
}

func extractClipArchive(root *os.Root, body io.Reader, maxBytes int) ([]string, error) {
	budget := int64(maxBytes)
	bounded := &io.LimitedReader{R: body, N: budget + clipboardArchiveOverhead + 1}
	reader := tar.NewReader(bounded)
	archive := clipArchive{root: root, bySource: make(map[string]*clipArchiveNode), usedNames: make(map[string]bool)}
	var total int64
	for count := 0; ; count++ {
		hdr, err := reader.Next()
		if bounded.N <= 0 {
			return nil, errClipArchiveTooLarge
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errClipArchiveInvalid
		}
		if count >= maxClipboardArchiveEntries || hdr.Size < 0 || hdr.Size > budget-total {
			return nil, errClipArchiveTooLarge
		}
		total += hdr.Size
		switch hdr.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg, tar.TypeDir:
		default:
			return nil, errClipArchiveInvalid
		}
		node, err := archive.addPath(hdr.Name, hdr.Typeflag == tar.TypeDir, hdr.ModTime)
		if err != nil {
			return nil, err
		}
		if node == nil || node.dir {
			continue
		}
		out, err := root.OpenFile(node.rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		n, copyErr := io.Copy(out, reader)
		closeErr := out.Close()
		if bounded.N <= 0 {
			return nil, errClipArchiveTooLarge
		}
		if n != hdr.Size || errors.Is(copyErr, io.ErrUnexpectedEOF) {
			return nil, errClipArchiveInvalid
		}
		if err := errors.Join(copyErr, closeErr); err != nil {
			return nil, err
		}
	}
	// tar.Reader stops at its end marker. Bound the whole upload, including padding.
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return nil, errClipArchiveInvalid
	}
	if bounded.N <= 0 {
		return nil, errClipArchiveTooLarge
	}
	if len(archive.topNames) == 0 {
		return nil, errClipArchiveInvalid
	}
	for i := len(archive.all) - 1; i >= 0; i-- {
		if node := archive.all[i]; !node.modTime.IsZero() {
			if err := root.Chtimes(node.rel, node.modTime, node.modTime); err != nil {
				log.Print("Could not preserve a staged clipboard file timestamp")
			}
		}
	}
	return archive.topNames, nil
}

func stageClipboardArchive(stagingDir string, body io.Reader, maxBytes int) (string, []string, error) {
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return "", nil, err
	}
	st, err := os.Lstat(stagingDir)
	if err != nil {
		return "", nil, err
	}
	if !st.IsDir() || IsDropSymlink(st) {
		return "", nil, os.ErrPermission
	}
	dir, err := os.MkdirTemp(stagingDir, clipboardBatchPrefix)
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(dir)
	var files []string
	if err == nil {
		files, err = extractClipArchive(root, body, maxBytes)
		err = errors.Join(err, root.Close())
	}
	if err != nil {
		return dir, nil, err
	}
	for i, name := range files {
		files[i] = filepath.Join(dir, name)
	}
	return dir, files, nil
}

type clipUploadReader struct {
	ctx  context.Context
	body io.Reader
}

func (r clipUploadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.body.Read(p)
}

func (s *Server) postClipboardFiles(w http.ResponseWriter, r *http.Request, vm *registeredVM, policy ClipboardPolicy) {
	if !policy.allowsGuestToHostFiles() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writer, ok := s.clip.(clipboardFileWriter)
	if !ok {
		http.Error(w, "file clipboard writes unavailable", http.StatusServiceUnavailable)
		return
	}
	var baseSeq *uint32
	if raw := r.Header.Get("X-Clip-Base-Seq"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			http.Error(w, "invalid X-Clip-Base-Seq", http.StatusBadRequest)
			return
		}
		base := uint32(n)
		baseSeq = &base
		if curSeq := s.clip.SequenceNumber(); curSeq != base {
			setClipboardSeq(w, curSeq)
			http.Error(w, errClipboardConflict.Error(), http.StatusConflict)
			return
		}
	} else {
		// Even a guest-to-host-only agent must not replace an intervening host copy.
		base := s.clip.SequenceNumber()
		baseSeq = &base
	}
	staging := &s.clipFileStaging
	if !staging.uploadMu.TryLock() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "clipboard file upload already in progress", http.StatusServiceUnavailable)
		return
	}
	defer staging.uploadMu.Unlock()
	uploadCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	controller := http.NewResponseController(w)
	deadlineSet := controller.SetReadDeadline(time.Now().Add(clipboardUploadTimeout)) == nil
	if deadlineSet {
		defer controller.SetReadDeadline(time.Time{})
	}
	s.mu.Lock()
	stagingDir, epoch := staging.dir, staging.epoch
	staging.uploadVM = vm.key
	staging.cancelUpload = func() {
		cancel()
		if deadlineSet {
			_ = controller.SetReadDeadline(time.Now())
		}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		staging.uploadVM = ""
		staging.cancelUpload = nil
		s.mu.Unlock()
	}()
	if !filepath.IsAbs(stagingDir) {
		http.Error(w, "clipboard file staging unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.ContentLength > int64(policy.MaxFileBytes)+clipboardArchiveOverhead {
		http.Error(w, "clipboard files too large", http.StatusRequestEntityTooLarge)
		return
	}
	dir, files, err := stageClipboardArchive(stagingDir, clipUploadReader{ctx: uploadCtx, body: r.Body}, policy.MaxFileBytes)
	keep := false
	defer func() {
		if !keep && dir != "" {
			s.mu.Lock()
			staging.cleanup = append(staging.cleanup, dir)
			s.mu.Unlock()
		}
		s.cleanupClipFiles()
	}()
	if err != nil {
		switch {
		case uploadCtx.Err() != nil:
			w.Header().Set("Connection", "close")
			http.Error(w, "clipboard file policy or session changed", http.StatusConflict)
		case errors.Is(err, errClipArchiveTooLarge):
			http.Error(w, "clipboard files too large", http.StatusRequestEntityTooLarge)
		case errors.Is(err, errClipArchiveInvalid):
			http.Error(w, errClipArchiveInvalid.Error(), http.StatusBadRequest)
		default:
			atomic.AddUint64(&s.clipStatsErr, 1)
			http.Error(w, "could not stage clipboard files", http.StatusInternalServerError)
		}
		return
	}

	s.clipWriteMu.Lock()
	s.mu.Lock()
	current := s.vms[vm.key]
	currentPolicy := s.effectiveClipboardPolicyLocked(vm.key)
	if current == nil || current.token != vm.token || current.regGen != vm.regGen ||
		staging.epoch != epoch || staging.dir != stagingDir || !currentPolicy.allowsGuestToHostFiles() ||
		currentPolicy.MaxFileBytes < policy.MaxFileBytes || uploadCtx.Err() != nil {
		s.mu.Unlock()
		s.clipWriteMu.Unlock()
		http.Error(w, "clipboard file policy or session changed", http.StatusConflict)
		return
	}
	seq, err := writer.writeClipboard(ClipPayload{Kind: ClipFiles, Files: files}, baseSeq)
	if err == nil {
		keep = true
		staging.batches = append(staging.batches, clipGuestBatch{vmKey: vm.key, dir: dir, createdAt: time.Now()})
		for len(staging.batches) > maxRetainedClipboardBatches {
			staging.cleanup = append(staging.cleanup, staging.batches[0].dir)
			staging.batches = staging.batches[1:]
		}
	}
	s.mu.Unlock()
	s.clipWriteMu.Unlock()
	if err != nil {
		if errors.Is(err, errClipboardConflict) {
			setClipboardSeq(w, seq)
			http.Error(w, errClipboardConflict.Error(), http.StatusConflict)
		} else {
			atomic.AddUint64(&s.clipStatsErr, 1)
			http.Error(w, "could not update the host clipboard", http.StatusInternalServerError)
		}
		return
	}
	atomic.AddUint64(&s.clipStatsG2H, 1)
	s.touchLastSeen(vm.key)
	s.broadcastClipChange()
	setClipboardSeq(w, seq)
	w.Header().Set("X-Clip-Kind", string(ClipFiles))
	w.WriteHeader(http.StatusOK)
}
