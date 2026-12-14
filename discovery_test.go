package main

import (
	"net/netip"
	"testing"
)

func TestDirectedBroadcast(t *testing.T) {
	for prefix, want := range map[string]string{
		"192.168.3.27/24": "192.168.3.255",
		"172.23.7.53/20":  "172.23.15.255",
		"10.0.5.70/26":    "10.0.5.127",
		"192.168.1.7/15":  "",
		"10.0.0.7/0":      "",
		"10.0.0.7/31":     "",
		"10.0.0.7/32":     "",
		"203.0.113.4/24":  "",
		"fd00::1/64":      "",
	} {
		got := discoveryBroadcast(netip.MustParsePrefix(prefix))
		if want == "" && got.IsValid() || want != "" && got.String() != want {
			t.Errorf("%s broadcast = %v, want %q", prefix, got, want)
		}
	}
	if got := discover(nil); got == nil || len(got) != 0 {
		t.Errorf("no interfaces should give an empty JSON array, got %#v", got)
	}
}

func TestDiscoveryPacket(t *testing.T) {
	nets := []netip.Prefix{netip.MustParsePrefix("192.168.0.4/24"), netip.MustParsePrefix("192.168.0.9/26")}
	request := "LANPAIR1abcdefghijklmnop"
	reply := request + "\x1f\x90"
	from := netip.MustParseAddrPort("192.168.0.5:48628")
	if got := discoveryReply(nets, from.Addr(), []byte(request), 8080); string(got) != reply {
		t.Fatalf("unexpected reply %q", got)
	}
	for _, bad := range []string{"", request[1:], "X" + request[1:], reply, request + "x"} {
		if got := discoveryReply(nets, from.Addr(), []byte(bad), 8080); got != nil {
			t.Errorf("replied to malformed query %q", bad)
		}
	}
	if got := discoveryURL(nets, from, []byte(request), []byte(reply)); got != "http://192.168.0.5:8080" {
		t.Fatalf("unexpected peer URL %q", got)
	}
	if got := discoveryURL(nets, netip.AddrPortFrom(from.Addr(), 3333), []byte(request), []byte(reply)); got != "" {
		t.Errorf("accepted reply from unexpected UDP port")
	}
	for _, bad := range []string{"", reply[:len(reply)-1], reply + "x", request + "\x00\x00", request[:8] + "Z" + reply[9:], request + "http://example.org"} {
		if got := discoveryURL(nets, from, []byte(request), []byte(bad)); got != "" {
			t.Errorf("accepted malformed or stale reply %q", bad)
		}
	}
	for _, host := range []string{"192.168.0.4", "192.168.0.9", "192.168.0.0", "192.168.0.63", "192.168.0.255", "192.168.1.5", "203.0.113.2"} {
		ip := netip.MustParseAddr(host)
		if got := discoveryReply(nets, ip, []byte(request), 8080); got != nil {
			t.Errorf("replied to %s", host)
		}
		if got := discoveryURL(nets, netip.AddrPortFrom(ip, 48628), []byte(request), []byte(reply)); got != "" {
			t.Errorf("accepted reply from %s", host)
		}
	}
}
