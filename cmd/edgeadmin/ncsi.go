package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
)

// NCSI checks the body of its HTTP 200 response. Keep account information
// off the probe origin. The browser navigates separately via /redirect.
// A browser without navigation headers can still render this document.
const windowsNotice = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=` + lanURL + `"><title>Raytone Edge Router</title><a href="` + lanURL + `">查看我的模型 · <span lang="en">View my models</span></a></html>`

const ncsiURL = "http://www.msftconnecttest.com/connecttest.txt"

// The resolver on an upstream hotspot can return private portal addresses.
// Check the actual dial target after DNS, with no proxy or redirect following.
var ncsiTransport = &http.Transport{
	DisableKeepAlives:      true,
	DisableCompression:     true,
	MaxConnsPerHost:        2,
	MaxResponseHeaderBytes: 8192,
	DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		d := net.Dialer{Control: func(_, target string, _ syscall.RawConn) error {
			dst, err := netip.ParseAddrPort(target)
			ip := dst.Addr()
			if err != nil || dst.Port() != 80 || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() ||
				netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
				return errors.New("invalid NCSI destination")
			}
			return nil
		}}
		return d.DialContext(ctx, "tcp4", address)
	},
}

// Only for an already diverted, late GET from the same released session.
// Reissue the fixed probe without any client headers, outside service.mu.
func replyNCSI(ctx context.Context, w http.ResponseWriter, transport http.RoundTripper) {
	const expected = "Microsoft Connect Test"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ncsiURL, nil)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(expected)+1)))
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != expected {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Write(body)
}
