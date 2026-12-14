package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"time"
)

const (
	discoveryPort = 48628
	discoveryTag  = "LANPAIR1"
	querySize     = len(discoveryTag) + 16
)

// Only send to directed broadcasts wholly inside private IPv4 space.
func discoveryBroadcast(p netip.Prefix) netip.Addr {
	if !p.Addr().Is4() || p.Bits() > 30 || !p.Masked().Addr().IsPrivate() {
		return netip.Addr{}
	}
	b := p.Addr().As4()
	binary.BigEndian.PutUint32(b[:], binary.BigEndian.Uint32(b[:])|(^uint32(0)>>p.Bits()))
	dst := netip.AddrFrom4(b)
	if !dst.IsPrivate() {
		return netip.Addr{}
	}
	return dst
}

func discoveryPeer(nets []netip.Prefix, ip netip.Addr) bool {
	found := false
	for _, p := range nets {
		if !p.Contains(ip) {
			continue
		}
		dst := discoveryBroadcast(p)
		if ip == p.Addr() || ip == p.Masked().Addr() || ip == dst {
			return false
		}
		found = found || dst.IsValid()
	}
	return found
}

// Request = protocol tag + 128-bit nonce. Reply = request + HTTP port.
func discoveryReply(nets []netip.Prefix, ip netip.Addr, request []byte, port uint16) []byte {
	if len(request) != querySize || string(request[:len(discoveryTag)]) != discoveryTag || !discoveryPeer(nets, ip) {
		return nil
	}
	return binary.BigEndian.AppendUint16(request, port)
}

func listenDiscovery(nets []netip.Prefix, port int, available func() bool) (io.Closer, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("invalid HTTP port")
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: discoveryPort})
	if err != nil {
		return nil, err
	}
	go func() {
		var buf [65535]byte // A truncated datagram is a read error on Windows.
		for {
			n, from, err := conn.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			if reply := discoveryReply(nets, from.Addr(), buf[:n], uint16(port)); reply != nil && available() {
				conn.WriteToUDPAddrPort(reply, from)
			}
		}
	}()
	return conn, nil
}

func discoveryURL(nets []netip.Prefix, from netip.AddrPort, request, reply []byte) string {
	if from.Port() != discoveryPort || len(reply) != querySize+2 || !bytes.Equal(reply[:querySize], request) {
		return ""
	}
	port := binary.BigEndian.Uint16(reply[querySize:])
	if port == 0 || !discoveryPeer(nets, from.Addr()) {
		return ""
	}
	return "http://" + netip.AddrPortFrom(from.Addr(), port).String()
}

func discover(nets []netip.Prefix) []string {
	urls := []string{}
	if len(nets) == 0 {
		return urls
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return urls
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(900 * time.Millisecond)); err != nil {
		return urls
	}
	var request [querySize]byte
	copy(request[:], discoveryTag)
	rand.Read(request[len(discoveryTag):])
	sent := make(map[netip.Addr]bool)
	for _, p := range nets {
		dst := discoveryBroadcast(p)
		if dst.IsValid() && !sent[dst] {
			if _, err := conn.WriteToUDPAddrPort(request[:], netip.AddrPortFrom(dst, discoveryPort)); err == nil {
				sent[dst] = true
			}
		}
	}
	if len(sent) == 0 {
		return urls
	}
	var buf [65535]byte
	seen := make(map[string]bool)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			break
		}
		if url := discoveryURL(nets, from, request[:], buf[:n]); url != "" && !seen[url] {
			seen[url] = true
			urls = append(urls, url)
		}
	}
	slices.Sort(urls)
	return urls
}
