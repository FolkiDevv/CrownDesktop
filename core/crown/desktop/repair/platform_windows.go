//go:build windows

package repair

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// windowsPlatform: the scheduled task of the elevation grant (the TUN service, ADR 0005), Toolhelp processes, the
// TCP tables of iphlpapi, the route table with the adapters' kinds, and the LAN proxy of WinINet.
type windowsPlatform struct {
	// task is the scheduled task's name (Sys::CoreElevation::TaskName in the Qt client).
	task string
}

// NewPlatform returns the probes of this OS. taskName is the TUN service's scheduled task.
func NewPlatform(taskName string) Platform { return &windowsPlatform{task: taskName} }

func (p *windowsPlatform) OS() string { return "windows" }

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetIpForwardTable2  = iphlpapi.NewProc("GetIpForwardTable2")
	procFreeMibTable        = iphlpapi.NewProc("FreeMibTable")
)

func runTool(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Output()
}

var taskEnabled = regexp.MustCompile(`(?s)<Settings>.*?<Enabled>(true|false)</Enabled>.*?</Settings>`)

func (p *windowsPlatform) Service(ctx context.Context) (ServiceState, error) {
	if p.task == "" {
		return ServiceUnknown, errors.New("repair: no task name")
	}
	out, err := runTool(ctx, "schtasks.exe", "/Query", "/TN", p.task, "/XML")
	if err != nil {
		// schtasks says "not found" in the user's language; whether the task is missing or the query failed cannot be
		// told apart reliably, so it is no answer (fail closed: a warning, not a finding).
		return ServiceUnknown, err
	}
	// The XML is UTF-16 with a BOM.
	text := decodeUTF16(out)
	m := taskEnabled.FindStringSubmatch(text)
	switch {
	case m == nil:
		// No <Enabled> in <Settings>: the default, enabled.
		if strings.Contains(text, "<Task") {
			return ServiceRunning, nil
		}
		return ServiceUnknown, errors.New("repair: unreadable task")
	case m[1] == "false":
		return ServiceStopped, nil
	default:
		return ServiceRunning, nil
	}
}

func decodeUTF16(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2+2*i:])
		}
		return windows.UTF16ToString(u)
	}
	return string(b)
}

func (p *windowsPlatform) EnableService(ctx context.Context, enabled bool) error {
	flag := "/DISABLE"
	if enabled {
		flag = "/ENABLE"
	}
	_, err := runTool(ctx, "schtasks.exe", "/Change", "/TN", p.task, flag)
	return err
}

// errFirewallNotPorted: the INetFwPolicy2 probe of the Qt client is not ported yet; DecideFirewall makes it a
// warning, never a pass.
var errFirewallNotPorted = errors.New("repair: firewall probe not ported")

func (p *windowsPlatform) FirewallBlocks(context.Context, []string) ([]string, error) {
	return nil, errFirewallNotPorted
}

func processNames() (map[int]string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	names := map[int]string{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		names[int(e.ProcessID)] = windows.UTF16ToString(e.ExeFile[:])
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return names, nil
}

func (p *windowsPlatform) Processes(context.Context) ([]Process, error) {
	names, err := processNames()
	if err != nil {
		return nil, err
	}
	out := make([]Process, 0, len(names))
	for pid, name := range names {
		out = append(out, Process{PID: pid, Name: name})
	}
	return out, nil
}

const tcpTableOwnerPIDListener = 3

// tcpListeners reads the listeners of one family from GetExtendedTcpTable (MIB_TCPTABLE_OWNER_PID / MIB_TCP6...).
func tcpListeners(family uint32) ([][2]int, error) {
	var size uint32
	var buf []byte
	for range 4 {
		var ptr unsafe.Pointer
		if len(buf) > 0 {
			ptr = unsafe.Pointer(&buf[0])
		}
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(ptr), uintptr(unsafe.Pointer(&size)), 0, uintptr(family),
			tcpTableOwnerPIDListener, 0)
		if r == 0 && len(buf) > 0 {
			break
		}
		if r != 0 && r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, syscall.Errno(r)
		}
		buf = make([]byte, size)
	}
	if len(buf) < 4 {
		return nil, errors.New("repair: empty tcp table")
	}
	n := int(binary.LittleEndian.Uint32(buf))
	// MIB_TCPROW_OWNER_PID: state, local addr, local port, remote addr, remote port, pid (6 × 4 bytes).
	// MIB_TCP6ROW_OWNER_PID: local addr 16, scope 4, port 4, remote addr 16, scope 4, port 4, state 4, pid 4.
	rowSize, portOff, pidOff := 24, 8, 20
	if family == windows.AF_INET6 {
		rowSize, portOff, pidOff = 56, 20, 52
	}
	var out [][2]int
	for i := range n {
		off := 4 + i*rowSize
		if off+rowSize > len(buf) {
			return nil, errors.New("repair: short tcp table")
		}
		row := buf[off : off+rowSize]
		// The port is in network order in the low two bytes.
		port := int(row[portOff])<<8 | int(row[portOff+1])
		pid := int(binary.LittleEndian.Uint32(row[pidOff:]))
		out = append(out, [2]int{port, pid})
	}
	return out, nil
}

func (p *windowsPlatform) Listeners(_ context.Context, ports []int) ([]Listener, error) {
	names, _ := processNames()
	var out []Listener
	for _, family := range []uint32{windows.AF_INET, windows.AF_INET6} {
		rows, err := tcpListeners(family)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			for _, port := range ports {
				if r[0] == port {
					out = append(out, Listener{Port: port, PID: r[1], Process: names[r[1]]})
				}
			}
		}
	}
	return out, nil
}

// MIB_IPFORWARD_ROW2 (104 bytes): InterfaceLuid 0, InterfaceIndex 8, DestinationPrefix {SOCKADDR_INET 12..40,
// PrefixLength 40}. SOCKADDR_INET: family 0..2, then for AF_INET the address at 4, for AF_INET6 at 8.
const forwardRow2Size = 104

func defaultRouteIndexes() (map[uint32]bool, error) {
	if err := procGetIpForwardTable2.Find(); err != nil {
		return nil, err
	}
	var table *byte
	if r, _, _ := procGetIpForwardTable2.Call(uintptr(windows.AF_UNSPEC), uintptr(unsafe.Pointer(&table))); r != 0 {
		return nil, syscall.Errno(r)
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(table)))
	n := *(*uint32)(unsafe.Pointer(table))
	rows := unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(table), 8)), int(n)*forwardRow2Size)
	out := map[uint32]bool{}
	for i := range int(n) {
		row := rows[i*forwardRow2Size : (i+1)*forwardRow2Size]
		index := binary.LittleEndian.Uint32(row[8:])
		family := binary.LittleEndian.Uint16(row[12:])
		plen := int(row[40])
		var addr []byte
		switch family {
		case windows.AF_INET:
			addr = row[16:20]
		case windows.AF_INET6:
			addr = row[20:36]
		default:
			continue
		}
		if isDefaultPrefix(addr, plen) {
			out[index] = true
		}
	}
	return out, nil
}

// isDefaultPrefix: 0/0, or one half of the split default route (0/1, 128/1), as a VPN sets them.
func isDefaultPrefix(addr []byte, plen int) bool {
	switch plen {
	case 0:
		return true
	case 1:
		return addr[0] == 0 || addr[0] == 0x80
	}
	return false
}

const (
	ifTypePPP        = 23
	ifTypePropVirt   = 53
	ifTypeTunnel     = 131
	ifTypeEthernet   = 6
	ifOperStatusUp   = 1
	gaaFlagSkipAny   = 0x2 | 0x4 | 0x8
	gaaFlagIncludeGW = 0x80
)

var tunnelWords = []string{"wintun", "tap-windows", "tap-", "wireguard", "openvpn", "vpn", "tunnel"}

func (p *windowsPlatform) DefaultRouteTunnels(context.Context) ([]Adapter, error) {
	routed, err := defaultRouteIndexes()
	if err != nil {
		return nil, err
	}
	size := uint32(16 << 10)
	var buf []byte
	for range 4 {
		buf = make([]byte, size)
		err = windows.GetAdaptersAddresses(windows.AF_UNSPEC, gaaFlagSkipAny, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	var out []Adapter
	others := 0
	var ppp []Adapter
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != ifOperStatusUp || !(routed[a.IfIndex] || routed[a.Ipv6IfIndex]) {
			continue
		}
		name := windows.UTF16PtrToString(a.FriendlyName)
		desc := windows.UTF16PtrToString(a.Description)
		lower := strings.ToLower(desc + " " + name)
		tunnel := a.IfType == ifTypeTunnel || a.IfType == ifTypePropVirt
		for _, w := range tunnelWords {
			tunnel = tunnel || strings.Contains(lower, w)
		}
		switch {
		case a.IfType == ifTypePPP:
			ppp = append(ppp, Adapter{Name: name, Description: desc})
		case tunnel:
			out = append(out, Adapter{Name: name, Description: desc})
		default:
			others++
		}
	}
	// PPP only beside another default route: PPPoE alone is the uplink itself.
	if others > 0 || len(out) > 0 {
		out = append(out, ppp...)
	}
	return out, nil
}

const internetSettings = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// ParseWinProxy reads WinINet's ProxyServer: "host:port" for every protocol, or "http=h:p;https=h:p;socks=h:p".
func ParseWinProxy(server string) []Endpoint {
	var out []Endpoint
	for _, part := range strings.Split(server, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		scheme := ""
		if k, v, ok := strings.Cut(part, "="); ok {
			scheme, part = strings.ToLower(k), v
		}
		part = strings.TrimPrefix(strings.TrimPrefix(part, "http://"), "socks://")
		host, portText, err := splitHostPort(part)
		if err != nil {
			continue
		}
		port, _ := strconv.Atoi(portText)
		out = append(out, Endpoint{Scheme: scheme, Host: host, Port: port})
	}
	return out
}

func splitHostPort(s string) (string, string, error) {
	if i := strings.LastIndexByte(s, ':'); i > 0 && !strings.Contains(s[i:], "]") {
		return strings.Trim(s[:i], "[]"), s[i+1:], nil
	}
	return s, "", errors.New("no port")
}

func readLanProxy() (enabled bool, server string, err error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettings, registry.QUERY_VALUE)
	if err != nil {
		return false, "", err
	}
	defer k.Close()
	e, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, "", err
	}
	server, _, err = k.GetStringValue("ProxyServer")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, "", err
	}
	return e != 0, server, nil
}

// ProxySlots reads the LAN proxy only; the proxies of dial-up and VPN connectoids are not ported yet.
func (p *windowsPlatform) ProxySlots(context.Context) ([]ProxySlot, error) {
	enabled, server, err := readLanProxy()
	if err != nil {
		return nil, err
	}
	return []ProxySlot{{ID: "lan", Enabled: enabled, Endpoints: ParseWinProxy(server)}}, nil
}

func setLanProxyEnabled(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettings, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	v := uint32(0)
	if on {
		v = 1
	}
	return k.SetDWordValue("ProxyEnable", v)
}

func (p *windowsPlatform) DisableProxySlot(_ context.Context, id string) (func() error, func() (bool, error), error) {
	if id != "lan" {
		return nil, nil, ErrUnsupported
	}
	enabled, server, err := readLanProxy()
	if err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, nil, errors.New("repair: proxy is off already")
	}
	if err := setLanProxyEnabled(false); err != nil {
		return nil, nil, err
	}
	still := func() (bool, error) {
		on, now, err := readLanProxy()
		return err == nil && !on && bytes.Equal([]byte(now), []byte(server)), err
	}
	return func() error { return setLanProxyEnabled(true) }, still, nil
}
