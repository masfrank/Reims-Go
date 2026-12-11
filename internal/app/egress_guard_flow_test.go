package app

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync"
	"testing"

	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/i18n"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
)

func startAppTestMockSOCKS5(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(src net.Conn) {
				defer src.Close()
				var h [2]byte
				if _, err := io.ReadFull(src, h[:]); err != nil || h[0] != 0x05 {
					return
				}
				m := make([]byte, h[1])
				if _, err := io.ReadFull(src, m); err != nil {
					return
				}
				_, _ = src.Write([]byte{0x05, 0x00})
				var req [4]byte
				if _, err := io.ReadFull(src, req[:]); err != nil {
					return
				}
				var host string
				switch req[3] {
				case 0x01:
					var b [4]byte
					_, _ = io.ReadFull(src, b[:])
					host = netip.AddrFrom4(b).String()
				case 0x03:
					var l [1]byte
					_, _ = io.ReadFull(src, l[:])
					db := make([]byte, l[0])
					_, _ = io.ReadFull(src, db)
					host = string(db)
				default:
					return
				}
				var pb [2]byte
				_, _ = io.ReadFull(src, pb[:])
				port := binary.BigEndian.Uint16(pb[:])
				dst, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
				if err != nil {
					return
				}
				defer dst.Close()
				_, _ = src.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				var pipe sync.WaitGroup
				pipe.Add(2)
				go func() { defer pipe.Done(); _, _ = io.Copy(dst, src); _ = dst.Close() }()
				go func() { defer pipe.Done(); _, _ = io.Copy(src, dst); _ = src.Close() }()
				pipe.Wait()
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(pStr)
	return h, p
}

func TestEgressGatePreStartDriftRevokeAndApproveFlow(t *testing.T) {
	app, mgr := newTestProxyPluginApp(t)
	sh, sp := startAppTestMockSOCKS5(t)

	var mu sync.Mutex
	curIP, curCC := "203.0.113.10", "HK"
	geoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ip, cc := curIP, curCC
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ip":"`+ip+`","country_code":"`+cc+`"}`)
	}))
	t.Cleanup(geoSrv.Close)

	app.egressProbeEndpoints = []string{geoSrv.URL + "/geo"}
	vmDir := t.TempDir()
	vmName := "mac-shield"
	app.rememberProxyVMDir(vmName, vmDir)

	if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
		"proxy_type":               "socks5",
		"proxy_host":               sh,
		"proxy_port":               sp,
		"dns_mode":                 "fake_ip",
		"egress_gate_mode":         "enforce",
		"egress_blocked_countries": "CN,HK,MO,RU",
		"egress_auto_pin_first_ip": true,
		"egress_max_ips_48h":       3,
		"egress_max_countries_48h": 1,
		"egress_check_interval_sec": 0,
	}); err != nil {
		t.Fatal(err)
	}

	sock := shortProxySockPath(t)
	cfg, err := app.resolveProxyRuntimeConfig(vmName)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Pre-start gate blocks HK exit cleanly before opening the bridge.
	_, err = app.ensureProxyBridgeWithOptions(vmName, vmDir, "", "52:54:00:aa:bb:cc", sock, cfg, false)
	var coded *i18n.CodedError
	if !errors.As(err, &coded) || coded.Code != "E_NETWORK_EGRESS_GATE_BLOCKED" {
		t.Fatalf("expected E_NETWORK_EGRESS_GATE_BLOCKED on HK exit, got %v", err)
	}

	// 2. Switch exit to US -> pre-start passes, auto-pins IP, opens bridge.
	mu.Lock()
	curIP, curCC = "198.51.100.10", "US"
	mu.Unlock()
	bridge, err := app.ensureProxyBridgeWithOptions(vmName, vmDir, "", "52:54:00:aa:bb:cc", sock, cfg, false)
	if err != nil {
		t.Fatalf("expected US exit gate to open bridge, got %v", err)
	}
	defer app.closeProxyBridges()

	rep, err := app.GetVMProxyEgressStatus(vmName)
	if err != nil || !rep.LeaseOpen || rep.PinnedIP != "198.51.100.10" {
		t.Fatalf("GetVMProxyEgressStatus(US) = (%+v, %v)", rep, err)
	}

	// 3. Simulated exit drift to JP -> live CheckVMProxyEgress immediately revokes lease & offers approval.
	mu.Lock()
	curIP, curCC = "198.51.100.88", "JP"
	mu.Unlock()
	driftRep, err := app.CheckVMProxyEgress(vmName)
	if err != nil {
		t.Fatal(err)
	}
	if driftRep.LeaseOpen || !driftRep.NeedsApproval || driftRep.Overall != egressguard.VerdictFail {
		t.Fatalf("expected revoked lease with NeedsApproval=true, got %+v", driftRep)
	}
	if blocked, _ := bridge.GateStatus(); !blocked {
		t.Fatal("expected running bridge TCP gate blocked after drift")
	}

	// 4. ApproveVMProxyExit re-pins JP IP, resets 48h baseline, and restores lease.
	approvedRep, err := app.ApproveVMProxyExit(vmName)
	if err != nil {
		t.Fatalf("ApproveVMProxyExit(JP): %v", err)
	}
	if !approvedRep.LeaseOpen || approvedRep.PinnedIP != "198.51.100.88" {
		t.Fatalf("expected open lease pinned to 198.51.100.88, got %+v", approvedRep)
	}
	if blocked, _ := bridge.GateStatus(); blocked {
		t.Fatal("expected running bridge gate restored after ApproveVMProxyExit")
	}

	// 5. Blocked country CN cannot be bypassed by ApproveVMProxyExit.
	mu.Lock()
	curIP, curCC = "203.0.113.250", "CN"
	mu.Unlock()
	if _, err := app.CheckVMProxyEgress(vmName); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ApproveVMProxyExit(vmName); !errors.As(err, &coded) || coded.Code != "E_NETWORK_EGRESS_GATE_BLOCKED" {
		t.Fatalf("expected ApproveVMProxyExit(CN) rejected, got %v", err)
	}
}
