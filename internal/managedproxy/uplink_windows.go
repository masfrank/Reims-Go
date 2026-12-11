//go:build windows

package managedproxy

import (
	"context"
	"net/netip"
	"runtime"
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"
)

const windowsHardwareInterface = 1 << 0

type uplinkCandidate struct {
	name   string
	metric uint64
	order  uint32
}

// PhysicalInterface resolves the preferred active physical IPv4 uplink adapter
// name on Windows so Mihomo bypasses third-party TUN adapters when possible.
// When none can be verified (such as inside nested VMs), it returns "" cleanly.
func PhysicalInterface(ctx context.Context) string {
	adapters, err := queryHardwareIPv4Adapters(ctx)
	if err != nil || len(adapters) == 0 || ctx.Err() != nil {
		return ""
	}
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET, &table); err != nil || table == nil {
		return ""
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	var list []uplinkCandidate
	for _, row := range table.Rows() {
		if row.DestinationPrefix.PrefixLength != 0 || row.Loopback != 0 {
			continue
		}
		if row.NextHop.Family != windows.AF_INET {
			continue
		}
		nh := (*windows.RawSockaddrInet4)(unsafe.Pointer(&row.NextHop))
		if nh.Addr == ([4]byte{}) {
			continue
		}
		c, ok := adapters[row.InterfaceIndex]
		if !ok {
			continue
		}
		list = append(list, uplinkCandidate{
			name:   c.name,
			metric: uint64(row.Metric) + uint64(c.metric),
			order:  c.order,
		})
	}
	if len(list) == 0 {
		return ""
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].metric != list[j].metric {
			return list[i].metric < list[j].metric
		}
		if list[i].order != list[j].order {
			return list[i].order < list[j].order
		}
		return list[i].name < list[j].name
	})
	return list[0].name
}

type hwAdapterInfo struct {
	name   string
	metric uint32
	order  uint32
}

func queryHardwareIPv4Adapters(ctx context.Context) (map[uint32]hwAdapterInfo, error) {
	size := uint32(15000)
	flags := uint32(windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER)
	var buffer []byte
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		buffer = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0])), &size)
		lastErr = err
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil, err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	out := map[uint32]hwAdapterInfo{}
	first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
	order := uint32(0)
	for cur := first; cur != nil; cur = cur.Next {
		order++
		if cur.OperStatus != windows.IfOperStatusUp || cur.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		if !isHardwareAdapter(cur.IfIndex) || !adapterHasUsableIPv4(cur) {
			continue
		}
		name := windows.UTF16PtrToString(cur.FriendlyName)
		if name == "" {
			continue
		}
		out[cur.IfIndex] = hwAdapterInfo{name: name, metric: cur.Ipv4Metric, order: order}
	}
	runtime.KeepAlive(buffer)
	return out, nil
}

func isHardwareAdapter(ifIndex uint32) bool {
	row := windows.MibIfRow2{InterfaceIndex: ifIndex}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
		return false
	}
	return row.OperStatus == windows.IfOperStatusUp && row.InterfaceAndOperStatusFlags&windowsHardwareInterface != 0
}

func adapterHasUsableIPv4(aa *windows.IpAdapterAddresses) bool {
	for u := aa.FirstUnicastAddress; u != nil; u = u.Next {
		if u.Address.Sockaddr == nil || u.Address.Sockaddr.Addr.Family != windows.AF_INET {
			continue
		}
		if u.DadState != windows.IpDadStatePreferred {
			continue
		}
		raw := (*windows.RawSockaddrInet4)(unsafe.Pointer(u.Address.Sockaddr))
		ip := netip.AddrFrom4(raw.Addr)
		if !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() {
			return true
		}
	}
	return false
}
