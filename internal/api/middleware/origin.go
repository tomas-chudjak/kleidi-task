package middleware

import (
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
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

// TrustedCaller guards routes that decide which commands run on this machine.
// They need either a server only this machine can reach, or a signed-in user.
func TrustedCaller(exposed bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, signedIn := core.UserFromContext(r.Context()); exposed && !signedIn {
				http.Error(w, "Forbidden: add a user with 'klt user add' to manage hooks on a network-facing server", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
