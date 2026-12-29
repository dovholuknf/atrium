package edge

import (
	"net"
	"net/http"
)

// LocalOperator reports whether a request is the machine's own user, at a browser or a shell on this machine. A share
// pointed at 127.0.0.1 also connects from loopback, so all three must hold:
//
//  1. the far end is a loopback address,
//  2. the Host names loopback, which a proxy that keeps the public Host fails,
//  3. no forwarding header is present. A caller can add one, but cannot strip one its proxy added.
//
// Still open: a raw TCP tunnel (ssh -L, socat) carries no header and keeps a loopback Host.
func LocalOperator(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return false
	}
	return LoopbackHost(r.Host) && !ViaProxy(r)
}

// proxyHeaders are the headers a forwarding proxy adds.
var proxyHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "X-Proxy"}

// ViaProxy reports whether a request carries a header a forwarding proxy adds.
func ViaProxy(r *http.Request) bool {
	for _, h := range proxyHeaders {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

// ProxyNote is the line a refusal adds when a proxy is why: "" otherwise.
func ProxyNote(r *http.Request) string {
	if !ViaProxy(r) && !(LoopbackRemote(r.RemoteAddr) && !LoopbackHost(r.Host)) {
		return ""
	}
	return ". this request came through a proxy (zrok or similar). run it from a browser or shell on the machine itself"
}

// LoopbackRemote reports whether a RemoteAddr is a loopback address. On its own
// it says nothing about who is asking. See LocalOperator.
func LoopbackRemote(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
