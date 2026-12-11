package managedproxy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func buildTestZipBytes(t *testing.T, entryName string, content []byte) (zipBytes []byte, sum string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(entryName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	h := sha256.Sum256(raw)
	return raw, hex.EncodeToString(h[:])
}

func TestDownloadCoreVerifiesSHAAndWritesMetadata(t *testing.T) {
	payload := []byte("fake-mihomo-pe-binary-for-test")
	zipData, zipSum := buildTestZipBytes(t, "mihomo-windows-amd64.exe", payload)
	licData := []byte("GPL-3.0 test license text")
	licHash := sha256.Sum256(licData)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/core.zip":
			_, _ = w.Write(zipData)
		case "/LICENSE":
			_, _ = w.Write(licData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origRun := runCoreVersion
	runCoreVersion = func(_ context.Context, bin string) (string, error) {
		got, err := os.ReadFile(bin)
		if err != nil {
			return "", err
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("extracted binary mismatch")
		}
		return "Mihomo Meta v1.19.33 test", nil
	}
	defer func() { runCoreVersion = origRun }()

	dataRoot := t.TempDir()
	meta, err := downloadCoreWithSpec(
		context.Background(),
		dataRoot,
		srv.Client(),
		CoreAsset{Platform: "windows-amd64", File: "core.zip", URL: srv.URL + "/core.zip", SHA256: zipSum},
		srv.URL+"/LICENSE",
		hex.EncodeToString(licHash[:]),
		nil,
	)
	if err != nil {
		t.Fatalf("downloadCoreWithSpec: %v", err)
	}
	if meta.DetectedVersion != "Mihomo Meta v1.19.33 test" {
		t.Fatalf("DetectedVersion = %q", meta.DetectedVersion)
	}
	resolved, err := CorePath(dataRoot)
	if err != nil {
		t.Fatalf("CorePath after install: %v", err)
	}
	if filepath.Dir(resolved) != CoreInstallDir(dataRoot) {
		t.Fatalf("CorePath = %q, want inside %q", resolved, CoreInstallDir(dataRoot))
	}
}

func TestFetchSubscriptionUserinfoAndHeaders(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != subscriptionUserAgent {
			t.Fatalf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), subscriptionUserAgent)
		}
		w.Header().Set("Subscription-Userinfo", "upload=100; download=200; total=1000; expire=1900000000; ignored=foo")
		_, _ = w.Write([]byte("proxies: []\n"))
	}))
	defer srv.Close()

	body, usage, err := Fetch(context.Background(), srv.Client(), srv.URL+"/sub")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(body) != "proxies: []\n" {
		t.Fatalf("body = %q", body)
	}
	if usage != "upload=100; download=200; total=1000; expire=1900000000" {
		t.Fatalf("usage = %q", usage)
	}
}

func TestControllerProbeBatchDelayAndConnections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/proxies/n1/delay":
			_, _ = w.Write([]byte(`{"delay":42}`))
		case "/proxies/n2/delay":
			http.Error(w, "timeout", http.StatusGatewayTimeout)
		case "/connections":
			_, _ = w.Write([]byte(`{"uploadTotal":123,"downloadTotal":456,"connections":[{"id":"c1","upload":10,"download":20,"metadata":{"network":"tcp","host":"api.anthropic.com","destinationPort":"443"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := &Manager{running: true, ctrlAddr: srv.Listener.Addr().String(), ctrlSecret: "test-secret"}
	s := DefaultStore()
	s.Sources = []Source{{
		ID: "s1",
		Nodes: []Node{
			{ID: "n1", Name: "US-1", Type: "ss", Config: map[string]any{"server": "198.51.100.1"}},
			{ID: "n2", Name: "US-2", Type: "ss", Config: map[string]any{"server": "198.51.100.2"}},
		},
	}}

	results, best, err := mgr.ProbeBatchDelay(context.Background(), s, []string{"n1", "n2"})
	if err != nil {
		t.Fatalf("ProbeBatchDelay: %v", err)
	}
	if best != "n1" || results[0].Delay != 42 || results[1].Error == "" {
		t.Fatalf("unexpected delay results: best=%q results=%+v", best, results)
	}
	snap, err := mgr.Connections(context.Background())
	if err != nil || snap.UploadTotal != 123 || len(snap.Connections) != 1 || snap.Connections[0].Host != "api.anthropic.com" {
		t.Fatalf("unexpected Connections snapshot: %+v err=%v", snap, err)
	}
}
