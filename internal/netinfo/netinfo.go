package netinfo

import (
	"net"
	"sort"
	"strings"
)

// Interface is a simplified view of a network interface used for LAN IP detection.
type Interface struct {
	Name  string
	Flags net.Flags
	Addrs []net.IP
}

var virtualIfacePrefixes = []string{
	"lo",
	"docker",
	"br-",
	"veth",
	"virbr",
	"cni",
	"flannel",
	"podman",
	"tailscale",
	"wg",
	"zt",
	"vboxnet",
	"vmnet",
	"kube",
	"cali",
	"cilium",
	"tun",
	"tap",
}

// DetectPrimaryLANIP returns a single active LAN IPv4 address suitable for Smart TV casting.
// It queries the OS routing table first (without transmitting packets) and falls back to
// active, non-loopback, non-virtual interfaces so Tailscale and Docker bridges are excluded.
func DetectPrimaryLANIP(routeProbe func() (net.IP, error), listIfaces func() ([]Interface, error)) string {
	if routeProbe == nil {
		routeProbe = defaultRouteProbe
	}
	if listIfaces == nil {
		listIfaces = systemInterfaces
	}

	ifaces, ifaceErr := listIfaces()

	if ip, err := routeProbe(); err == nil && isUsableLANIPv4(ip) {
		if ifaceErr != nil || len(ifaces) == 0 || belongsToPhysicalUpIface(ip, ifaces) {
			return ip.To4().String()
		}
	}

	if ifaceErr != nil {
		return ""
	}

	type candidate struct {
		ip   string
		prio int
	}
	var candidates []candidate
	for _, iface := range ifaces {
		if !isPhysicalUpIface(iface) {
			continue
		}
		for _, ip := range iface.Addrs {
			if !isUsableLANIPv4(ip) {
				continue
			}
			v4 := ip.To4()
			candidates = append(candidates, candidate{
				ip:   v4.String(),
				prio: ipPriority(v4),
			})
		}
	}

	if len(candidates) == 0 {
		return ""
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].prio < candidates[j].prio
	})
	return candidates[0].ip
}

func defaultRouteProbe() (net.IP, error) {
	conn, err := net.Dial("udp4", "1.1.1.1:80")
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	udpAddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || udpAddr.IP == nil {
		return nil, net.InvalidAddrError("missing local UDP IP")
	}
	return udpAddr.IP, nil
}

func systemInterfaces() ([]Interface, error) {
	sysIfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]Interface, 0, len(sysIfaces))
	for _, sif := range sysIfaces {
		rawAddrs, err := sif.Addrs()
		if err != nil {
			continue
		}
		var ips []net.IP
		for _, a := range rawAddrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP != nil {
				ips = append(ips, ipnet.IP)
			}
		}
		out = append(out, Interface{
			Name:  sif.Name,
			Flags: sif.Flags,
			Addrs: ips,
		})
	}
	return out, nil
}

func isPhysicalUpIface(iface Interface) bool {
	if iface.Flags&net.FlagUp == 0 {
		return false
	}
	if iface.Flags&net.FlagLoopback != 0 {
		return false
	}
	if iface.Flags&net.FlagPointToPoint != 0 {
		return false
	}
	lower := strings.ToLower(iface.Name)
	for _, prefix := range virtualIfacePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	return true
}

func belongsToPhysicalUpIface(target net.IP, ifaces []Interface) bool {
	t4 := target.To4()
	if t4 == nil {
		return false
	}
	for _, iface := range ifaces {
		if !isPhysicalUpIface(iface) {
			continue
		}
		for _, ip := range iface.Addrs {
			if ip4 := ip.To4(); ip4 != nil && ip4.Equal(t4) {
				return true
			}
		}
	}
	return false
}

func isUsableLANIPv4(ip net.IP) bool {
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() || v4.IsLinkLocalUnicast() || v4.IsMulticast() {
		return false
	}
	// Exclude RFC 6598 Carrier-Grade NAT (100.64.0.0/10), commonly used by Tailscale.
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return false
	}
	return true
}

func ipPriority(v4 net.IP) int {
	switch {
	case v4[0] == 192 && v4[1] == 168:
		return 0
	case v4[0] == 10:
		return 1
	case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31:
		return 2
	default:
		return 3
	}
}
