package main

import (
	"net/netip"
	"testing"
)

func TestNetworkBoundary(t *testing.T) {
	nets := []netip.Prefix{netip.MustParsePrefix("192.168.3.15/24")}
	for _, c := range []struct {
		host, remote string
		want         bool
	}{
		{"127.0.0.1:8731", "127.0.0.1:43100", true},
		{"192.168.3.15:8731", "192.168.3.44:12345", true},
		{"192.168.3.15:8731", "192.168.4.44:12345", false},
		{"192.168.3.15:8731", "203.0.113.12:12345", false},
		{"127.0.0.1:8731", "192.168.3.44:12345", false},
		{"example.org:8731", "127.0.0.1:43100", false},
		{"192.168.3.15:123", "192.168.3.44:12345", false},
		{"192.168.3.16:8731", "192.168.3.44:12345", false},
	} {
		if allowed(nets, 8731, c.host, c.remote) != c.want {
			t.Errorf("unexpected access for %s to %s", c.remote, c.host)
		}
	}
}

func TestPreferredAddresses(t *testing.T) {
	for _, test := range []struct {
		cidr string
		ok   bool
	}{
		{"192.168.0.3/24", true}, {"10.5.8.4/32", false}, {"203.0.113.9/24", false}, {"fd00::1/64", false},
	} {
		if usable(netip.MustParsePrefix(test.cidr)) != test.ok {
			t.Errorf("unexpected LAN candidate %s", test.cidr)
		}
	}
	if !secondary("vEthernet (WSL)") || !secondary("VMware Network Adapter VMnet1") || secondary("以太网") || secondary("WLAN") {
		t.Fatal("virtual adapters should be listed after Ethernet/Wi-Fi")
	}
}
