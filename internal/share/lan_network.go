package share

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"ferry/internal/netmon"
)

// ListLANInterfaces returns active physical IPv4 interfaces suitable for LAN sharing.
func ListLANInterfaces() ([]netmon.LANInterface, error) {
	ifaces, err := netmon.ListPhysicalLANInterfaces()
	if err == nil && len(ifaces) > 0 {
		return ifaces, nil
	}
	return fallbackLANInterfaces()
}

func fallbackLANInterfaces() ([]netmon.LANInterface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("无法读取本机网络接口")
	}
	var out []netmon.LANInterface
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || isVirtualLANInterface(iface.Name) {
			continue
		}
		values, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, value := range values {
			prefix, err := netip.ParsePrefix(value.String())
			if err != nil {
				continue
			}
			addr := prefix.Addr().Unmap()
			if !addr.Is4() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || !addr.IsGlobalUnicast() {
				continue
			}
			out = append(out, netmon.LANInterface{Name: iface.Name, IP: addr.String()})
		}
	}
	return out, nil
}

func isVirtualLANInterface(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "ferrytun") {
		return true
	}
	return netmon.ClassifyVirtualAdapter(name, "") != ""
}

func localLANAddress(bindIP string) (string, error) {
	addresses, err := localLANAddresses()
	if err != nil {
		return "", err
	}
	if bindIP != "" {
		wanted, _ := netip.ParseAddr(bindIP)
		for _, address := range addresses {
			if wanted.Unmap() == address.Unmap() {
				return address.String(), nil
			}
		}
		return "", errors.New("分享监听地址不属于本机活动网络接口")
	}
	if physical, err := netmon.ListPhysicalLANInterfaces(); err == nil && len(physical) > 0 {
		return physical[0].IP, nil
	}
	return pickBestFallbackAddress(addresses)
}

func pickBestFallbackAddress(addresses []netip.Addr) (string, error) {
	slices.SortFunc(addresses, compareFallbackAddr)
	for _, address := range addresses {
		if !address.IsLoopback() && address.IsGlobalUnicast() {
			return address.String(), nil
		}
	}
	return "", errors.New("未找到可用于分享的本机局域网地址")
}

func compareFallbackAddr(a, b netip.Addr) int {
	if a.Is4() != b.Is4() {
		if a.Is4() {
			return -1
		}
		return 1
	}
	if pa, pb := addrSharePriority(a), addrSharePriority(b); pa != pb {
		return pa - pb
	}
	return a.Compare(b)
}

func addrSharePriority(addr netip.Addr) int {
	if !addr.Is4() {
		return 5
	}
	ip := addr.As4()
	switch {
	case ip[0] == 192 && ip[1] == 168:
		return 0
	case ip[0] == 10:
		return 1
	case ip[0] == 172 && ip[1] == 19:
		return 4
	case ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31:
		return 2
	case ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127:
		return 4
	default:
		return 3
	}
}

func localLANAddresses() ([]netip.Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("无法读取本机网络接口")
	}
	var addresses []netip.Addr
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		values, err := iface.Addrs()
		if err != nil {
			return nil, errors.New("无法读取本机网络接口地址")
		}
		for _, value := range values {
			prefix, err := netip.ParsePrefix(value.String())
			if err != nil {
				continue
			}
			address := prefix.Addr().Unmap()
			if address.Is6() && address.IsLinkLocalUnicast() {
				address = address.WithZone(strconv.Itoa(iface.Index))
			}
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

type lanListener struct {
	net.Listener
	slots chan struct{}
}

func (l *lanListener) Accept() (net.Conn, error) {
	for {
		connection, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &lanConnection{Conn: connection, slots: l.slots}, nil
		default:
			connection.Close()
		}
	}
}

type lanConnection struct {
	net.Conn
	slots chan struct{}
	once  sync.Once
	err   error
}

func (c *lanConnection) Close() error {
	c.once.Do(func() {
		c.err = c.Conn.Close()
		<-c.slots
	})
	return c.err
}
