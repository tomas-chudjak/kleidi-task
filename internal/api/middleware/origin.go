package middleware

import (
	"net"
	"net/http"
	"slices"
	"strings"
)

// AllowedHosts rejects requests addressed to any name but this machine and the
// given ones. A web page can point its own domain at 127.0.0.1 and then counts
// as same-origin; the Host header still carries that domain.
func AllowedHosts(names []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := r.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			host = strings.Trim(host, "[]")
			if !IsLoopback(host) && !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, host) }) {
				http.Error(w, "Forbidden: this server does not answer to this host name. Start it with 'klt serve --allowed-host <name>' to allow it.", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// IsLoopback reports whether a host name or address always means this machine.
func IsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
