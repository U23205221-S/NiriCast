package netinfo_test

import (
	"errors"
	"net"
	"testing"

	"github.com/renzosandovalmio/niricast/internal/netinfo"
)

func TestDetectPrimaryLANIP(t *testing.T) {
	tests := []struct {
		name       string
		routeIP    net.IP
		routeErr   error
		ifaces     []netinfo.Interface
		want       string
	}{
		{
			name:    "returns single active LAN IP from default route and ignores Tailscale and DOWN Docker bridges",
			routeIP: net.ParseIP("192.168.1.61"),
			ifaces: []netinfo.Interface{
				{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, Addrs: []net.IP{net.ParseIP("127.0.0.1")}},
				{Name: "wlan0", Flags: net.FlagUp | net.FlagBroadcast | net.FlagMulticast, Addrs: []net.IP{net.ParseIP("192.168.1.61")}},
				{Name: "tailscale0", Flags: net.FlagUp | net.FlagPointToPoint, Addrs: []net.IP{net.ParseIP("100.113.49.93")}},
				{Name: "docker0", Flags: net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("172.17.0.1")}},
				{Name: "br-04b00e138141", Flags: net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("172.18.0.1")}},
			},
			want: "192.168.1.61",
		},
		{
			name:    "ignores Tailscale CGNAT route (exit node) and falls back to physical LAN interface",
			routeIP: net.ParseIP("100.113.49.93"),
			ifaces: []netinfo.Interface{
				{Name: "tailscale0", Flags: net.FlagUp | net.FlagPointToPoint, Addrs: []net.IP{net.ParseIP("100.113.49.93")}},
				{Name: "docker0", Flags: net.FlagUp | net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("172.17.0.1")}},
				{Name: "enp3s0", Flags: net.FlagUp | net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("192.168.0.25")}},
			},
			want: "192.168.0.25",
		},
		{
			name:     "falls back to interface scan when default route probe fails offline",
			routeErr: errors.New("network unreachable"),
			ifaces: []netinfo.Interface{
				{Name: "br-a4aa8297e606", Flags: net.FlagUp | net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("172.19.0.1")}},
				{Name: "wg0", Flags: net.FlagUp | net.FlagPointToPoint, Addrs: []net.IP{net.ParseIP("10.8.0.2")}},
				{Name: "wlan0", Flags: net.FlagUp | net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("10.0.0.42")}},
			},
			want: "10.0.0.42",
		},
		{
			name:     "returns empty string when only loopback and virtual/down interfaces exist",
			routeErr: errors.New("offline"),
			ifaces: []netinfo.Interface{
				{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, Addrs: []net.IP{net.ParseIP("127.0.0.1")}},
				{Name: "docker0", Flags: net.FlagUp | net.FlagBroadcast, Addrs: []net.IP{net.ParseIP("172.17.0.1")}},
				{Name: "wlan0", Flags: 0, Addrs: []net.IP{net.ParseIP("192.168.1.61")}},
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := netinfo.DetectPrimaryLANIP(
				func() (net.IP, error) { return tt.routeIP, tt.routeErr },
				func() ([]netinfo.Interface, error) { return tt.ifaces, nil },
			)
			if got != tt.want {
				t.Fatalf("DetectPrimaryLANIP() = %q, want %q", got, tt.want)
			}
		})
	}
}
