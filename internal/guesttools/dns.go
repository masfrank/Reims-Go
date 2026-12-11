package guesttools

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/netproxy"
)

const (
	DefaultHostDNSDoHURL = "https://dns.alidns.com/dns-query"
	dnsMediaType         = "application/dns-message"
	maxDNSQuery          = 4096
	maxDNSResponse       = 65535
	dnsHeaderSize        = 12
	dnsTimeout           = 5 * time.Second

	dnsA     = 1
	dnsNS    = 2
	dnsCNAME = 5
	dnsPTR   = 12
	dnsMX    = 15
	dnsTXT   = 16
	dnsAAAA  = 28
	dnsSRV   = 33
	dnsIN    = 1

	dnsSERVFAIL = 2
	dnsNXDOMAIN = 3
	dnsNOTIMP   = 4
	dnsQR       = 0x8000
	dnsOpcode   = 0x7800
	dnsRD       = 0x0100
	dnsRA       = 0x0080
)

type HostDNSConfig struct {
	Mode   string `json:"mode"`
	DoHURL string `json:"doh_url"`
}

func (c HostDNSConfig) WithDefaults() HostDNSConfig {
	if c.Mode == "" {
		c.Mode = "system"
	}
	if c.DoHURL == "" {
		c.DoHURL = DefaultHostDNSDoHURL
	}
	return c
}

func (c HostDNSConfig) Validate() error {
	if c.Mode != "system" && c.Mode != "doh" {
		return fmt.Errorf("invalid host DNS mode %q", c.Mode)
	}
	if c.DoHURL == "" {
		return nil
	}
	u, err := url.Parse(c.DoHURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("DoH URL must be an HTTPS endpoint")
	}
	return nil
}

type HostDNSTestResult struct {
	Domain    string   `json:"domain"`
	Addresses []string `json:"addresses"`
	ElapsedMS int64    `json:"elapsed_ms"`
}

type dnsResolver interface {
	LookupIP(context.Context, string, string) ([]net.IP, error)
	LookupNS(context.Context, string) ([]*net.NS, error)
	LookupCNAME(context.Context, string) (string, error)
	LookupAddr(context.Context, string) ([]string, error)
	LookupMX(context.Context, string) ([]*net.MX, error)
	LookupTXT(context.Context, string) ([]string, error)
	LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error)
}

type hostDNS struct {
	resolver dnsResolver
	client   *http.Client
}

func newHostDNS() hostDNS {
	client := netproxy.NewClient()
	client.Timeout = dnsTimeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return hostDNS{resolver: net.DefaultResolver, client: client}
}

var defaultHostDNS = newHostDNS()

type dnsQuestion struct {
	id, flags, qtype, class uint16
	name                    string
	wireName                []byte
}

// readDNSName expands a wire name while preserving label boundaries. Pointers
// refer to prior occurrences, and the expanded name is limited to 255 bytes.
func readDNSName(msg []byte, offset int) ([]byte, int, error) {
	name := make([]byte, 0, 32)
	end := 0
	limit := len(msg)
	for {
		if offset >= limit {
			break
		}
		n := int(msg[offset])
		switch {
		case n == 0:
			if end == 0 {
				end = offset + 1
			}
			return append(name, 0), end, nil
		case n <= 63 && offset+1+n <= limit && len(name)+1+n < 255:
			name = append(name, msg[offset:offset+1+n]...)
			offset += 1 + n
			continue
		case n&0xc0 == 0xc0 && offset+1 < limit:
			target := (n&0x3f)<<8 | int(msg[offset+1])
			if target >= dnsHeaderSize && target < offset {
				if end == 0 {
					end = offset + 2
				}
				limit, offset = offset, target
				continue
			}
		}
		break
	}
	return nil, 0, errors.New("invalid DNS name")
}

func dnsNameForLookup(wire []byte) string {
	if len(wire) == 1 {
		return "."
	}
	var name strings.Builder
	for i := 0; wire[i] != 0; {
		n := int(wire[i])
		label := wire[i+1 : i+1+n]
		if bytes.ContainsAny(label, ".\x00") {
			return ""
		}
		name.Write(label)
		name.WriteByte('.')
		i += n + 1
	}
	return name.String()
}

type dnsRecord struct {
	name       []byte
	rrtype     uint16
	class      uint16
	data       []byte
	dataOffset int
}

func readDNSRecord(msg []byte, offset int) (dnsRecord, int, error) {
	name, fields, err := readDNSName(msg, offset)
	if err != nil || fields+10 > len(msg) {
		return dnsRecord{}, 0, errors.New("invalid DNS record")
	}
	end := fields + 10 + int(binary.BigEndian.Uint16(msg[fields+8:]))
	if end > len(msg) {
		return dnsRecord{}, 0, errors.New("truncated DNS record")
	}
	return dnsRecord{
		name: name, rrtype: binary.BigEndian.Uint16(msg[fields:]),
		class: binary.BigEndian.Uint16(msg[fields+2:]), data: msg[fields+10 : end],
		dataOffset: fields + 10,
	}, end, nil
}

func readDNSMessage(msg []byte) (dnsQuestion, []dnsRecord, error) {
	if len(msg) < dnsHeaderSize || binary.BigEndian.Uint16(msg[4:]) != 1 {
		return dnsQuestion{}, nil, errors.New("expected a single DNS question")
	}
	wire, end, err := readDNSName(msg, dnsHeaderSize)
	if err != nil || end+4 > len(msg) {
		return dnsQuestion{}, nil, errors.New("invalid DNS question")
	}
	q := dnsQuestion{
		id: binary.BigEndian.Uint16(msg), flags: binary.BigEndian.Uint16(msg[2:]),
		wireName: wire, name: dnsNameForLookup(wire),
		qtype: binary.BigEndian.Uint16(msg[end:]), class: binary.BigEndian.Uint16(msg[end+2:]),
	}
	answerCount := int(binary.BigEndian.Uint16(msg[6:]))
	recordCount := answerCount + int(binary.BigEndian.Uint16(msg[8:])) + int(binary.BigEndian.Uint16(msg[10:]))
	offset := end + 4
	var answers []dnsRecord
	for i := 0; i < recordCount; i++ {
		record, next, err := readDNSRecord(msg, offset)
		if err != nil {
			return dnsQuestion{}, nil, err
		}
		if i < answerCount {
			answers = append(answers, record)
		}
		offset = next
	}
	if offset != len(msg) {
		return dnsQuestion{}, nil, errors.New("unexpected trailing DNS data")
	}
	return q, answers, nil
}

func parseDNSQuery(msg []byte) (dnsQuestion, error) {
	if len(msg) > maxDNSQuery {
		return dnsQuestion{}, errors.New("DNS query exceeds 4096 bytes")
	}
	q, _, err := readDNSMessage(msg)
	if err != nil {
		return dnsQuestion{}, err
	}
	if q.flags&dnsQR != 0 {
		return dnsQuestion{}, errors.New("expected a DNS query")
	}
	return q, nil
}

func encodeDNSName(name string) ([]byte, error) {
	if name == "." {
		return []byte{0}, nil
	}
	wire := make([]byte, 0, len(name)+2)
	for label := range strings.SplitSeq(strings.TrimSuffix(name, "."), ".") {
		if len(label) == 0 || len(label) > 63 || len(wire)+len(label)+2 > 255 {
			return nil, errors.New("invalid DNS label")
		}
		wire = append(wire, byte(len(label)))
		wire = append(wire, label...)
	}
	return append(wire, 0), nil
}

func (q dnsQuestion) message(flags uint16, answers [][]byte) []byte {
	msg := make([]byte, dnsHeaderSize)
	binary.BigEndian.PutUint16(msg, q.id)
	binary.BigEndian.PutUint16(msg[2:], flags)
	binary.BigEndian.PutUint16(msg[4:], 1)
	binary.BigEndian.PutUint16(msg[6:], uint16(len(answers)))
	msg = append(msg, q.wireName...)
	msg = binary.BigEndian.AppendUint16(msg, q.qtype)
	msg = binary.BigEndian.AppendUint16(msg, q.class)
	for _, data := range answers {
		msg = append(msg, 0xc0, 0x0c)
		msg = binary.BigEndian.AppendUint16(msg, q.qtype)
		msg = binary.BigEndian.AppendUint16(msg, q.class)
		// The system resolver does not expose the upstream TTL.
		msg = binary.BigEndian.AppendUint32(msg, 0)
		msg = binary.BigEndian.AppendUint16(msg, uint16(len(data)))
		msg = append(msg, data...)
		if len(msg) > maxDNSResponse {
			return q.response(dnsSERVFAIL, nil)
		}
	}
	return msg
}

func (q dnsQuestion) response(rcode uint16, answers [][]byte) []byte {
	return q.message(dnsQR|dnsRA|q.flags&(dnsRD|dnsOpcode)|rcode, answers)
}

func reverseDNSAddress(name string) (string, error) {
	labels := strings.Split(strings.ToLower(strings.TrimSuffix(name, ".")), ".")
	switch {
	case len(labels) == 6 && labels[4] == "in-addr" && labels[5] == "arpa":
		ip := net.ParseIP(strings.Join([]string{labels[3], labels[2], labels[1], labels[0]}, "."))
		if ip != nil {
			return ip.String(), nil
		}
	case len(labels) == 34 && labels[32] == "ip6" && labels[33] == "arpa":
		addr := make([]byte, 0, 39)
		for i := 31; i >= 0; i-- {
			if len(labels[i]) != 1 {
				return "", errors.New("invalid PTR name")
			}
			addr = append(addr, labels[i][0])
			if i > 0 && i%4 == 0 {
				addr = append(addr, ':')
			}
		}
		if ip := net.ParseIP(string(addr)); ip != nil {
			return ip.String(), nil
		}
	}
	return "", errors.New("invalid PTR name")
}

func (d hostDNS) lookup(ctx context.Context, q dnsQuestion) ([][]byte, error) {
	var answers [][]byte
	addName := func(prefix []byte, name string) error {
		wire, err := encodeDNSName(name)
		if err != nil {
			return err
		}
		answers = append(answers, append(prefix, wire...))
		return nil
	}
	switch q.qtype {
	case dnsA, dnsAAAA:
		network := "ip4"
		if q.qtype == dnsAAAA {
			network = "ip6"
		}
		ips, err := d.resolver.LookupIP(ctx, network, q.name)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if q.qtype == dnsA {
				answers = append(answers, ip.To4())
			} else {
				answers = append(answers, ip.To16())
			}
		}
	case dnsNS:
		records, err := d.resolver.LookupNS(ctx, q.name)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			if err := addName(nil, record.Host); err != nil {
				return nil, err
			}
		}
	case dnsCNAME:
		name, err := d.resolver.LookupCNAME(ctx, q.name)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(strings.TrimSuffix(q.name, "."), strings.TrimSuffix(name, ".")) {
			if err := addName(nil, name); err != nil {
				return nil, err
			}
		}
	case dnsPTR:
		addr, err := reverseDNSAddress(q.name)
		if err != nil {
			return nil, nil
		}
		names, err := d.resolver.LookupAddr(ctx, addr)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if err := addName(nil, name); err != nil {
				return nil, err
			}
		}
	case dnsMX:
		records, err := d.resolver.LookupMX(ctx, q.name)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			prefix := binary.BigEndian.AppendUint16(nil, record.Pref)
			if err := addName(prefix, record.Host); err != nil {
				return nil, err
			}
		}
	case dnsTXT:
		records, err := d.resolver.LookupTXT(ctx, q.name)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			var data []byte
			for len(record) > 255 {
				data = append(data, 255)
				data = append(data, record[:255]...)
				record = record[255:]
			}
			data = append(data, byte(len(record)))
			answers = append(answers, append(data, record...))
		}
	case dnsSRV:
		_, records, err := d.resolver.LookupSRV(ctx, "", "", q.name)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			prefix := binary.BigEndian.AppendUint16(nil, record.Priority)
			prefix = binary.BigEndian.AppendUint16(prefix, record.Weight)
			prefix = binary.BigEndian.AppendUint16(prefix, record.Port)
			if err := addName(prefix, record.Target); err != nil {
				return nil, err
			}
		}
	}
	return answers, nil
}

func (d hostDNS) forwardDoH(ctx context.Context, endpoint string, raw []byte, q dnsQuestion) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", dnsMediaType)
	req.Header.Set("Accept", dnsMediaType)
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("DoH upstream returned HTTP %d", resp.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != dnsMediaType {
		return nil, errors.New("DoH upstream returned an invalid content type")
	}
	msg, err := io.ReadAll(io.LimitReader(resp.Body, maxDNSResponse+1))
	if err != nil {
		return nil, err
	}
	if len(msg) > maxDNSResponse {
		return nil, errors.New("DoH upstream response exceeds 65535 bytes")
	}
	reply, _, err := readDNSMessage(msg)
	if err != nil || reply.flags&dnsQR == 0 || reply.flags&dnsOpcode != q.flags&dnsOpcode ||
		reply.id != q.id || reply.qtype != q.qtype || reply.class != q.class ||
		!bytes.EqualFold(reply.wireName, q.wireName) {
		return nil, errors.New("DoH upstream returned an invalid DNS response")
	}
	return msg, nil
}

func dnsNameNotFound(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}

func (d hostDNS) resolve(ctx context.Context, cfg HostDNSConfig, raw []byte, q dnsQuestion) ([]byte, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if q.flags&dnsOpcode != 0 {
		return q.response(dnsNOTIMP, nil), nil
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	if cfg.Mode == "system" && q.class == dnsIN && q.name != "" {
		switch q.qtype {
		case dnsA, dnsAAAA, dnsNS, dnsCNAME, dnsPTR, dnsMX, dnsTXT, dnsSRV:
			answers, err := d.lookup(ctx, q)
			switch {
			case err == nil:
				return q.response(0, answers), nil
			case !dnsNameNotFound(err):
				return nil, err
			}
			switch q.qtype {
			case dnsA, dnsAAAA:
				otherNetwork := "ip6"
				if q.qtype == dnsAAAA {
					otherNetwork = "ip4"
				}
				ips, err := d.resolver.LookupIP(ctx, otherNetwork, q.name)
				if err != nil && !dnsNameNotFound(err) {
					return nil, err
				}
				if len(ips) == 0 {
					return q.response(dnsNXDOMAIN, nil), nil
				}
			case dnsPTR:
				return q.response(dnsNXDOMAIN, nil), nil
			}
			return q.response(0, nil), nil
		}
	}
	return d.forwardDoH(ctx, cfg.DoHURL, raw, q)
}

func TestHostDNSProxy(ctx context.Context, cfg HostDNSConfig, domain string) (HostDNSTestResult, error) {
	return defaultHostDNS.test(ctx, cfg, domain)
}

func (s *Server) SetHostDNSConfig(cfg HostDNSConfig) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		cfg = (HostDNSConfig{}).WithDefaults()
	}
	s.mu.Lock()
	s.hostDNSConfig = cfg
	s.mu.Unlock()
}

func (s *Server) handleDNSQuery(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(dnsTimeout))
	vm := s.authenticateToken(bearerToken(r))
	if vm == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.RLock()
	st := s.envGuard.stateFor(vm.key, false)
	proxyIsolated := st != nil && st.policy.ProxyIsolated
	hostDNSEnabled := vm.hostDNSEnabled
	s.mu.RUnlock()
	if !hostDNSEnabled || proxyIsolated {
		http.Error(w, "host DNS is disabled", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxDNSQuery+1))
	if err != nil {
		http.Error(w, "could not read DNS query", http.StatusBadRequest)
		return
	}
	q, err := parseDNSQuery(raw)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	cfg := s.hostDNSConfig
	s.mu.RUnlock()
	reply, err := s.hostDNS.resolve(r.Context(), cfg, raw, q)
	if err != nil {
		reply = q.response(dnsSERVFAIL, nil)
	}
	w.Header().Set("Content-Type", dnsMediaType)
	_, _ = w.Write(reply)
}

func (d hostDNS) test(ctx context.Context, cfg HostDNSConfig, domain string) (HostDNSTestResult, error) {
	wire, err := encodeDNSName(domain)
	if err != nil {
		return HostDNSTestResult{}, err
	}
	start := time.Now()
	q := dnsQuestion{flags: dnsRD, class: dnsIN, wireName: wire, name: dnsNameForLookup(wire)}
	result := HostDNSTestResult{Domain: domain}
	var lookupErr error
	for _, qtype := range []uint16{dnsA, dnsAAAA} {
		q.qtype = qtype
		msg, err := d.resolve(ctx, cfg, q.message(q.flags, nil), q)
		if err != nil {
			lookupErr = err
			continue
		}
		reply, answers, err := readDNSMessage(msg)
		if err != nil {
			return HostDNSTestResult{}, err
		}
		if rcode := reply.flags & 0xf; rcode != 0 {
			lookupErr = fmt.Errorf("DNS response code %d", rcode)
			continue
		}
		aliases := make(map[string]string)
		for _, record := range answers {
			if record.class == q.class && record.rrtype == dnsCNAME {
				target, end, err := readDNSName(msg, record.dataOffset)
				if err == nil && end == record.dataOffset+len(record.data) {
					aliases[strings.ToLower(dnsNameForLookup(record.name))] = strings.ToLower(dnsNameForLookup(target))
				}
			}
		}
		names := make(map[string]bool)
		for name := strings.ToLower(q.name); name != "" && !names[name]; name = aliases[name] {
			names[name] = true
		}
		addressSize := net.IPv4len
		if qtype == dnsAAAA {
			addressSize = net.IPv6len
		}
		for _, record := range answers {
			if record.class == q.class && record.rrtype == qtype && len(record.data) == addressSize &&
				names[strings.ToLower(dnsNameForLookup(record.name))] {
				result.Addresses = append(result.Addresses, net.IP(record.data).String())
			}
		}
	}
	if len(result.Addresses) == 0 {
		if lookupErr == nil {
			lookupErr = errors.New("DNS response contained no IP addresses")
		}
		return HostDNSTestResult{}, lookupErr
	}
	result.ElapsedMS = time.Since(start).Milliseconds()
	return result, nil
}
