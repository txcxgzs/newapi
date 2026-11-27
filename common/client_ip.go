package common

import (
	"net"
	"net/netip"
	"strings"

	"github.com/gin-gonic/gin"
)

var (
	cloudflarePrefixes []netip.Prefix
	privatePrefixes    []netip.Prefix
)

func init() {
	for _, cidr := range defaultCloudflareProxyCIDRs {
		if p, err := netip.ParsePrefix(cidr); err == nil {
			cloudflarePrefixes = append(cloudflarePrefixes, p)
		}
	}
	for _, cidr := range []string{
		"127.0.0.0/8",
		"::1/128",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"fc00::/7",
	} {
		if p, err := netip.ParsePrefix(cidr); err == nil {
			privatePrefixes = append(privatePrefixes, p)
		}
	}
}

// ClientIPMeta carries the resolved non-Cloudflare client IP and Cloudflare/HTTP
// request signals extracted safely on the server side.
type ClientIPMeta struct {
	IP                     string `json:"ip"`
	CFIPCountry            string `json:"cf_ipcountry,omitempty"`
	CFRay                  string `json:"cf_ray,omitempty"`
	CFConnectingIP         string `json:"cf_connecting_ip,omitempty"`
	XForwardedFor          string `json:"x_forwarded_for,omitempty"`
	RemoteAddr             string `json:"remote_addr,omitempty"`
	IsCloudflare           bool   `json:"is_cloudflare,omitempty"`
	UserAgent              string `json:"user_agent,omitempty"`
	AcceptLanguage         string `json:"accept_language,omitempty"`
	SecCHUA                string `json:"sec_ch_ua,omitempty"`
	SecCHUAMobile          string `json:"sec_ch_ua_mobile,omitempty"`
	SecCHUAPlatform        string `json:"sec_ch_ua_platform,omitempty"`
	SecCHUAPlatformVersion string `json:"sec_ch_ua_platform_version,omitempty"`
	SecCHUAArch            string `json:"sec_ch_ua_arch,omitempty"`
	SecCHUAModel           string `json:"sec_ch_ua_model,omitempty"`
	SecCHUABitness         string `json:"sec_ch_ua_bitness,omitempty"`
	SecCHUAFullVersionList string `json:"sec_ch_ua_full_version_list,omitempty"`
}

func IsCloudflareIP(ipStr string) bool {
	addr, err := parseCleanIP(ipStr)
	if err != nil {
		return false
	}
	for _, p := range cloudflarePrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func isPrivateOrLoopbackIP(ipStr string) bool {
	addr, err := parseCleanIP(ipStr)
	if err != nil {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() {
		return true
	}
	for _, p := range privatePrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func parseCleanIP(raw string) (netip.Addr, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return netip.Addr{}, net.InvalidAddrError("empty ip")
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	trimmed = strings.Trim(trimmed, "[]")
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return netip.Addr{}, err
	}
	return addr.Unmap(), nil
}

// IPSubnetPrefix returns the normalized /24 (IPv4) or /64 (IPv6) prefix for
// cross-referencing multi-account registrations on the same residential subnet.
func IPSubnetPrefix(ipStr string) string {
	addr, err := parseCleanIP(ipStr)
	if err != nil {
		return ""
	}
	if addr.Is4() {
		p, err := addr.Prefix(24)
		if err != nil {
			return ""
		}
		return p.String()
	}
	p, err := addr.Prefix(64)
	if err != nil {
		return ""
	}
	return p.String()
}

// ExtractRealClientIP resolves the true client IP while ensuring Cloudflare
// edge proxy IPs are unwrapped when forwarded behind Cloudflare or local Nginx.
func ExtractRealClientIP(c *gin.Context) string {
	return ExtractClientIPMeta(c).IP
}

// ExtractClientIPMeta extracts Cloudflare-aware real IP and HTTP Client Hints.
func ExtractClientIPMeta(c *gin.Context) ClientIPMeta {
	var meta ClientIPMeta
	if c == nil || c.Request == nil {
		return meta
	}

	h := c.Request.Header
	meta.CFIPCountry = strings.TrimSpace(h.Get("CF-IPCountry"))
	meta.CFRay = strings.TrimSpace(h.Get("CF-Ray"))
	meta.CFConnectingIP = strings.TrimSpace(h.Get("CF-Connecting-IP"))
	meta.XForwardedFor = strings.TrimSpace(h.Get("X-Forwarded-For"))
	meta.RemoteAddr = strings.TrimSpace(c.Request.RemoteAddr)
	meta.UserAgent = strings.TrimSpace(h.Get("User-Agent"))
	meta.AcceptLanguage = strings.TrimSpace(h.Get("Accept-Language"))
	meta.SecCHUA = strings.TrimSpace(h.Get("Sec-CH-UA"))
	meta.SecCHUAMobile = strings.TrimSpace(h.Get("Sec-CH-UA-Mobile"))
	meta.SecCHUAPlatform = strings.TrimSpace(h.Get("Sec-CH-UA-Platform"))
	meta.SecCHUAPlatformVersion = strings.TrimSpace(h.Get("Sec-CH-UA-Platform-Version"))
	meta.SecCHUAArch = strings.TrimSpace(h.Get("Sec-CH-UA-Arch"))
	meta.SecCHUAModel = strings.TrimSpace(h.Get("Sec-CH-UA-Model"))
	meta.SecCHUABitness = strings.TrimSpace(h.Get("Sec-CH-UA-Bitness"))
	meta.SecCHUAFullVersionList = strings.TrimSpace(h.Get("Sec-CH-UA-Full-Version-List"))

	resolved := strings.TrimSpace(c.ClientIP())
	peerTrusted := isPrivateOrLoopbackIP(meta.RemoteAddr) || IsCloudflareIP(meta.RemoteAddr)
	meta.IsCloudflare = meta.CFConnectingIP != "" || meta.CFRay != "" || IsCloudflareIP(resolved) || IsCloudflareIP(meta.RemoteAddr)

	// Guard against double-proxy configurations (e.g., CF -> Nginx -> App with
	// TRUSTED_PROXIES missing CF CIDRs or Nginx overriding X-Real-IP with CF edge IP).
	if (resolved == "" || IsCloudflareIP(resolved)) && peerTrusted {
		candidates := []string{
			meta.CFConnectingIP,
			strings.TrimSpace(h.Get("True-Client-IP")),
		}
		if meta.XForwardedFor != "" {
			parts := strings.Split(meta.XForwardedFor, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidates = append(candidates, strings.TrimSpace(parts[i]))
			}
		}
		for _, cand := range candidates {
			addr, err := parseCleanIP(cand)
			if err != nil {
				continue
			}
			candIP := addr.String()
			if !IsCloudflareIP(candIP) && !isPrivateOrLoopbackIP(candIP) {
				resolved = candIP
				break
			}
		}
	}

	if addr, err := parseCleanIP(resolved); err == nil {
		meta.IP = addr.String()
	} else {
		meta.IP = resolved
	}
	return meta
}
