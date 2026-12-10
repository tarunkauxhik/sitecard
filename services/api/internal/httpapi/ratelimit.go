package httpapi

import (
	"context"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

func clientIP(r *http.Request, trustCF bool) netip.Addr {
	if trustCF {
		values := r.Header.Values("CF-Connecting-IP")
		if len(values) != 1 {
			return netip.Addr{}
		}
		ip, err := netip.ParseAddr(values[0])
		if err != nil || ip.Zone() != "" {
			return netip.Addr{}
		}
		return ip
	}
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return remote.Addr()
}

func withRateLimit(trustCF bool, allow func(context.Context, netip.Addr) time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r, trustCF)
		if !ip.IsValid() {
			skipBodyDrain(w, r)
			writeScanError(w, http.StatusBadRequest, "invalid_client_ip", "The client IP address is invalid.")
			return
		}
		if retry := allow(r.Context(), ip); retry > 0 {
			rateLimited.Add(r.Context(), 1, metric.WithAttributes(attribute.String("http.route", r.Pattern)))
			skipBodyDrain(w, r)
			seconds := (retry + time.Second - 1) / time.Second
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
			writeScanError(w, http.StatusTooManyRequests, "rate_limited", "Too many scans.")
			return
		}
		next(w, r)
	}
}

func skipBodyDrain(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor == 1 && r.ContentLength != 0 {
		// net/http otherwise tries to drain an unread request body before replying.
		w.Header().Set("Connection", "close")
	}
}
