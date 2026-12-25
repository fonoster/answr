package engine

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// LocalOnly is for a server without a key that only this machine can reach. A web page of any site can still send it
// requests, from the browser of whoever is on this machine, so it refuses those. It also refuses a Host that isn't this
// machine: a site can point its own name here, and its pages then look as if they came from this server.
func LocalOnly(next http.Handler) http.Handler {
	pages := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r.Host) || pages.Check(r) != nil {
			writeFailure(w, &failure{http.StatusForbidden, "forbidden_origin", "",
				"without a key, this server takes no requests from web pages of other sites, nor for another host"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocal(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || err == nil && ip.Unmap().IsLoopback()
}
