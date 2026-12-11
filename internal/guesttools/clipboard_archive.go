package guesttools

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	clipboardArchiveOverhead = 4 << 20
	maxClipboardArchiveDepth = 32
)

var errClipboardArchiveLimit = errors.New("clipboard archive exceeds the transfer limit")

func (s *Server) serveClipboardArchive(w http.ResponseWriter, r *http.Request, vm *registeredVM) {
	id := r.URL.Query().Get("drop_id")
	if !dropIDPattern.MatchString(id) {
		http.Error(w, "invalid clipboard share", http.StatusBadRequest)
		return
	}
	if !s.clipArchiveMu.TryLock() {
		http.Error(w, "another clipboard download is in progress", http.StatusServiceUnavailable)
		return
	}
	defer s.clipArchiveMu.Unlock()
	deadline := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	controller := http.NewResponseController(w)
	if controller.SetWriteDeadline(deadline) == nil {
		defer controller.SetWriteDeadline(time.Time{})
	}

	s.mu.RLock()
	current := s.vms[vm.key]
	policy := s.effectiveClipboardPolicyLocked(vm.key)
	var store *dropShareStore
	if current != nil && current.regGen == vm.regGen && policy.allowsHostToGuestFiles() {
		store = current.dropShares
	}
	s.mu.RUnlock()
	if store == nil {
		http.Error(w, "clipboard files unavailable", http.StatusForbidden)
		return
	}
	share := store.touch(id, true)
	if share == nil || !share.clipboard {
		http.NotFound(w, r)
		return
	}
	fs := &dropWebDAVFS{
		store:       store,
		shouldScrub: func() bool { return s.shouldScrubTransfer(vm.key) },
		allowClipboard: func() bool {
			s.mu.RLock()
			defer s.mu.RUnlock()
			policyNow := s.effectiveClipboardPolicyLocked(vm.key)
			return s.vms[vm.key] == current && current.regGen == vm.regGen &&
				policyNow.allowsHostToGuestFiles() && policyNow.MaxFileBytes >= policy.MaxFileBytes
		},
	}
	archive := clipboardArchive{ctx: ctx, fs: fs, id: id, remaining: int64(policy.MaxFileBytes)}
	for _, name := range share.order {
		if err := archive.appendEntry(name, 1); err != nil {
			writeClipboardArchiveError(w, err)
			return
		}
	}
	length, err := archive.wireSize(int64(policy.MaxFileBytes) + clipboardArchiveOverhead)
	if err != nil {
		writeClipboardArchiveError(w, err)
		return
	}
	if !fs.allowClipboard() {
		writeClipboardArchiveError(w, os.ErrPermission)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Cache-Control", "no-store")
	if err := archive.stream(w); err != nil {
		// Close the connection instead of marking a partial archive as complete.
		panic(http.ErrAbortHandler)
	}
}

func writeClipboardArchiveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, errClipboardArchiveLimit):
		http.Error(w, errClipboardArchiveLimit.Error(), http.StatusRequestEntityTooLarge)
	case errors.Is(err, os.ErrPermission):
		http.Error(w, "clipboard files unavailable", http.StatusForbidden)
	default:
		http.Error(w, "clipboard files unavailable", http.StatusNotFound)
	}
}

type clipboardArchive struct {
	ctx       context.Context
	fs        *dropWebDAVFS
	id        string
	remaining int64
	headers   []tar.Header
}

func (a *clipboardArchive) appendEntry(name string, depth int) error {
	if depth > maxClipboardArchiveDepth || len(a.headers) >= MaxSharedFiles {
		return errClipboardArchiveLimit
	}
	if err := a.ctx.Err(); err != nil {
		return err
	}
	rel, err := davRelativePath(name)
	if err != nil || rel != name || strings.ContainsAny(name, "\r\n\t") {
		return os.ErrPermission
	}
	file, err := a.fs.OpenFile(a.ctx, path.Join(a.id, name), os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return err
	}
	header := tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0644, Size: st.Size(), Format: tar.FormatPAX,
		ModTime: st.ModTime().Truncate(time.Second)}
	if st.IsDir() {
		header.Name += "/"
		header.Typeflag, header.Mode, header.Size = tar.TypeDir, 0755, 0
	}
	if header.Size < 0 || header.Size > a.remaining {
		return errClipboardArchiveLimit
	}
	a.remaining -= header.Size
	a.headers = append(a.headers, header)
	if !st.IsDir() {
		return nil
	}
	for {
		children, err := file.Readdir(32)
		for _, child := range children {
			if err := a.appendEntry(path.Join(name, child.Name()), depth+1); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type archiveByteCounter struct{ size, limit int64 }

func (c *archiveByteCounter) Write(data []byte) (int, error) {
	if int64(len(data)) > c.limit-c.size {
		return 0, errClipboardArchiveLimit
	}
	c.size += int64(len(data))
	return len(data), nil
}

func (a *clipboardArchive) wireSize(limit int64) (int64, error) {
	counter := &archiveByteCounter{limit: limit}
	writer := tar.NewWriter(counter)
	var zeros [32 << 10]byte
	for _, header := range a.headers {
		if err := a.ctx.Err(); err != nil {
			return 0, err
		}
		if err := writer.WriteHeader(&header); err != nil {
			return 0, err
		}
		for left := header.Size; left > 0; {
			n, err := writer.Write(zeros[:min(left, int64(len(zeros)))])
			if err != nil {
				return 0, err
			}
			left -= int64(n)
		}
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}
	return counter.size, nil
}

func (a *clipboardArchive) stream(w io.Writer) error {
	writer := tar.NewWriter(w)
	for _, header := range a.headers {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		if err := writer.WriteHeader(&header); err != nil {
			return err
		}
		if header.Typeflag == tar.TypeDir {
			continue
		}
		file, err := a.fs.OpenFile(a.ctx, path.Join(a.id, header.Name), os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		st, err := file.Stat()
		if err == nil && (!st.Mode().IsRegular() || st.Size() != header.Size) {
			err = os.ErrInvalid
		}
		if err == nil {
			_, err = io.CopyN(writer, file, header.Size)
		}
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	return writer.Close()
}
