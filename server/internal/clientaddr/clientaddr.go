// Package clientaddr tells who a request comes from.
package clientaddr

import (
	"net"
	"net/http"
	"strings"
)

// IP trusts X-Forwarded-For only from the local Caddy proxy.
func IP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if parsed := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); parsed != nil {
			return parsed.String()
		}
	}
	return host
}
