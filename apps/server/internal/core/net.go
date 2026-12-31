package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var mappedV4 = regexp.MustCompile(`^::ffff:(\d+\.\d+\.\d+\.\d+)$`)

// IsPrivateIP is true for loopback, private, link-local, CGNAT, multicast and other
// non-public addresses, and for anything that isn't an address.
func IsPrivateIP(ip string) bool {
	v := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ip)), "["), "]")
	if strings.Contains(v, ":") {
		if m := mappedV4.FindStringSubmatch(v); m != nil {
			return IsPrivateIP(m[1])
		}
		if v == "::" || v == "::1" {
			return true
		}
		head := strings.SplitN(v, ":", 2)[0]
		if head == "" {
			head = "0"
		}
		first, err := strconv.ParseUint(head, 16, 32)
		if err != nil {
			return true
		}
		switch {
		case first&0xfe00 == 0xfc00, // fc00::/7 unique local
			first&0xffc0 == 0xfe80,            // fe80::/10 link-local
			first&0xff00 == 0xff00,            // ff00::/8 multicast
			strings.HasPrefix(v, "64:ff9b:"),  // NAT64 can reach IPv4 private space
			strings.HasPrefix(v, "2001:db8:"): // documentation
			return true
		}
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) != 4 {
		return true
	}
	var n [4]int
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 || x > 255 {
			return true
		}
		n[i] = x
	}
	a, b := n[0], n[1]
	return a == 0 || a == 10 || a == 127 ||
		(a == 100 && b >= 64 && b <= 127) || // CGNAT
		(a == 169 && b == 254) || // link-local, cloud metadata
		(a == 172 && b >= 16 && b <= 31) ||
		(a == 192 && b == 168) ||
		(a == 192 && b == 0) ||
		(a == 198 && (b == 18 || b == 19)) ||
		a >= 224 // multicast and reserved
}

// ReadTextLimited reads at most max bytes of a body, then stops downloading.
func ReadTextLimited(body io.Reader, max int) string {
	if body == nil {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(body, int64(max)))
	return strings.ToValidUTF8(string(b), "�")
}

var (
	digitsDots  = regexp.MustCompile(`^[\d.]+$`)
	hostName    = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	localSuffix = regexp.MustCompile(`(^|\.)(localhost|local|internal|lan|home|arpa)$`)
)

// IsSafeHost reports whether a host is a public name whose every address is public.
func IsSafeHost(ctx context.Context, pc *ProviderContext, host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if digitsDots.MatchString(h) || strings.Contains(h, ":") {
		return !IsPrivateIP(h)
	}
	if !hostName.MatchString(h) || localSuffix.MatchString(h) {
		return false
	}
	resolve := pc.ResolveHost
	if resolve == nil {
		return true
	}
	ips, err := resolve(ctx, h)
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if IsPrivateIP(ip) {
			return false
		}
	}
	return true
}

// DNSResolveHost looks a host up with the system resolver.
func DNSResolveHost(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

// DNSResolveMx looks a domain's mail exchangers up with the system resolver.
func DNSResolveMx(ctx context.Context, domain string) ([]MX, error) {
	recs, err := net.DefaultResolver.LookupMX(ctx, domain)
	if err != nil {
		return nil, err
	}
	out := make([]MX, len(recs))
	for i, r := range recs {
		out[i] = MX{Exchange: strings.TrimSuffix(r.Host, "."), Priority: int(r.Pref)}
	}
	return out, nil
}

var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Do sends a request through pc.Fetch, or a real client that doesn't follow redirects.
func (pc *ProviderContext) Do(req *http.Request) (*http.Response, error) {
	if pc.Fetch != nil {
		return pc.Fetch(req)
	}
	return noRedirects.Do(req)
}

// NetErrorText is what went wrong with a request, without the URL: Go's errors quote it whole, and
// a URL can hold a key, a filled-in secret, or be the secret itself (a Slack webhook).
func NetErrorText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

// publicOnly connects only to public addresses: the check is on the address dialled, after DNS, so a
// name that resolved to a public address when IsSafeHost looked can't switch to a private one.
var publicOnly = &http.Client{
	CheckRedirect: noRedirects.CheckRedirect,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil || IsPrivateIP(host) {
				return errPrivateAddress
			}
			return nil
		}}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	},
}

var errPrivateAddress = errors.New("refusing to call a private or local address")

// DoPublic is Do for a URL someone typed (an HTTP column, a webhook): it never connects to a private
// or local address. A test's Fetch stands in for it as for Do.
func (pc *ProviderContext) DoPublic(req *http.Request) (*http.Response, error) {
	if pc.Fetch != nil {
		return pc.Fetch(req)
	}
	return publicOnly.Do(req)
}
