package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sebest/xff"
	"github.com/tierklinik-dobersberg/apis/pkg/data"
	"github.com/tierklinik-dobersberg/apis/pkg/log"
)

var clientIPContextKey = struct{ s string }{s: "clientIPContextKey"}

// WithRealIP associates the IP address ip with a context.
func WithRealIP(ctx context.Context, ip net.IP) context.Context {
	return context.WithValue(ctx, clientIPContextKey, ip)
}

// RealIPFromContext returns the IP address of the client associated
// with ctx. This requires WithRealIP to construct an appropriate context
// value before. Use the WithTrustedProxies CreateOption to automatically
// extract XFF headers and add the client IP to the request context.
func RealIPFromContext(ctx context.Context) net.IP {
	v, _ := ctx.Value(clientIPContextKey).(net.IP)

	return v
}

func getLocalAddresses() (map[string][]string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	result := make(map[string][]string, len(ifaces))

	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			slog.Error("failed to get IP addresses for interface", "iface", iface.Name, "error", err)

			continue
		}

		for _, a := range addrs {
			switch v := a.(type) {
			case *net.IPAddr:
				if v.IP.To4() == nil {
					continue
				}

				if xff.IsPublicIP(v.IP) {
					continue
				}

				ones, _ := v.IP.DefaultMask().Size()
				result[iface.Name] = append(result[iface.Name], fmt.Sprintf("%s/%d", v.IP, ones))

			case *net.IPNet:
				if v.IP.To4() == nil {
					continue
				}

				if xff.IsPublicIP(v.IP) {
					continue
				}

				ones, _ := v.Mask.Size()
				result[iface.Name] = append(result[iface.Name], fmt.Sprintf("%s/%d", v.IP, ones))

			default:
				slog.Warn("unsupported interface address type", "type", fmt.Sprintf("%T", a))
			}
		}
	}

	return result, nil
}

// WithTrustedProxies adds a HTTP middleware that extracts the
// real client IP address from X-Forwareded-For headers.
func WithTrustedProxies(networks []string) CreateOption {
	return func(srv *http.Server) error {
		allIfaces, err := getLocalAddresses()
		if err != nil {
			return fmt.Errorf("failed to enumerate interace addresses: %w", err)
		}

		// create a slice of net.IPNet
		var ipNets []*net.IPNet
		var lock sync.RWMutex

		// parseNetworks resolves the trusted networks. DNS lookups are
		// performed without holding the lock so slow lookups do not block
		// incoming requests.
		parseNetworks := func() error {
			nets := make([]string, 0, len(networks))

			for _, n := range networks {
				ifaceAddr, ok := allIfaces[n]
				if ok {
					// this is an interface name
					nets = append(nets, ifaceAddr...)

					continue
				}

				if n == "local" {
					// all iface addresses
					for _, addrs := range allIfaces {
						nets = append(nets, addrs...)
					}

					continue
				}

				// try to parse it as net.IPNet
				if _, _, err := net.ParseCIDR(n); err == nil {
					nets = append(nets, n)

					continue
				}

				if ips, err := net.LookupIP(n); err == nil {
					for _, ip := range ips {
						bits := 128
						if ip.To4() != nil {
							bits = 32
						}

						nets = append(nets, fmt.Sprintf("%s/%d", ip, bits))
					}

					continue
				}

				return fmt.Errorf("failed to determine IP address or network for %q", n)
			}

			// remove all duplicates
			nets = data.MapToSlice(
				data.IndexSlice(nets, func(n string) string { return n }),
			)

			parsedNets := make([]*net.IPNet, len(nets))
			for idx, n := range nets {
				_, parsed, err := net.ParseCIDR(n)
				if err != nil {
					return fmt.Errorf("failed to parse %s: %w", n, err)
				}

				parsedNets[idx] = parsed
			}

			lock.Lock()
			ipNets = parsedNets
			lock.Unlock()

			return nil
		}

		if err := parseNetworks(); err != nil {
			return err
		}

		go func() {
			ticker := time.NewTicker(time.Minute)

			for range ticker.C {
				if err := parseNetworks(); err != nil {
					slog.Error("failed to refresh trusted networks", "error", err)
				}
			}
		}()

		isAllowed := func(ip net.IP) bool {
			lock.RLock()
			defer lock.RUnlock()

			for _, n := range ipNets {
				if n.Contains(ip) {
					return true
				}
			}

			return false
		}

		prevHandler := srv.Handler

		srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			realIP := realClientIP(r, isAllowed)

			if realIP != nil {
				l := log.L(ctx)

				ctx = WithRealIP(ctx, realIP)
				ctx = log.WithLogger(ctx, l.With("remoteIP", realIP.String()))

				r = r.WithContext(ctx)
			}

			prevHandler.ServeHTTP(w, r)
		})

		return nil
	}
}

// realClientIP determines the IP address of the client that sent r.
// If the direct peer is a trusted proxy, the X-Forwarded-For chain is
// walked from right to left (i.e. starting at the hop closest to us) and
// the first address that is not a trusted proxy is returned. Entries left
// of that address are controlled by the client and must not be trusted.
// If all addresses in the chain are trusted, the left-most valid one is
// returned.
func realClientIP(r *http.Request, isTrusted func(net.IP) bool) net.IP {
	if r.RemoteAddr == "" {
		return nil
	}

	sip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}

	peer := net.ParseIP(sip)
	if peer == nil {
		return nil
	}

	if !isTrusted(peer) {
		// this seems to be the real client IP
		return peer
	}

	// multiple X-Forwarded-For headers must be treated as a single,
	// comma separated list (RFC 7230, section 3.2.2).
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}

	result := peer
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(hops[i]))
		if ip == nil {
			// we cannot reason about anything left of an invalid entry.
			break
		}

		result = ip

		if !isTrusted(ip) {
			break
		}
	}

	return result
}
