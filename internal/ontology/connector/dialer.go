package connector

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/utils"
)

// EnvOntologyDBAllowlist 配置允许连接的私有/内网业务数据库白名单，
// 支持逗号分隔的精确主机名、*.domain 通配符、IP 与 CIDR（如 10.0.0.0/8）。
const EnvOntologyDBAllowlist = "WEKNORA_ONTOLOGY_DB_ALLOWLIST"

// 非数据库高危服务端口，即使在 DB 连接场景也禁止探测，同时保留 5432/3306 等数据库端口。
var restrictedNonDBPorts = map[string]bool{
	"22":    true, // SSH
	"23":    true, // Telnet
	"25":    true, // SMTP
	"445":   true, // SMB
	"3389":  true, // RDP
	"6379":  true, // Redis
	"27017": true, // MongoDB
	"9200":  true, // Elasticsearch
	"2379":  true, // etcd
	"2380":  true, // etcd
	"8500":  true, // Consul
	"4001":  true, // etcd (legacy)
}

var restrictedDBHostnames = map[string]bool{
	"localhost":                true,
	"localhost.localdomain":    true,
	"metadata.google.internal": true,
	"metadata.goog":            true,
	"instance-data":            true,
}

var restrictedDBHostSuffixes = []string{
	".local",
	".internal",
	".localhost",
}

// 供单元测试注入替换的网络解析与拨号钩子。
var (
	dbLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return net.DefaultResolver.LookupIPAddr(ctx, host)
	}
	dbDialRaw = func(ctx context.Context, network, addr string, timeout time.Duration) (net.Conn, error) {
		dialer := &net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}
		return dialer.DialContext(ctx, network, addr)
	}
)

type dbAllowlist struct {
	exactHosts    map[string]bool
	wildcardZones []string
	ips           []net.IP
	cidrs         []*net.IPNet
}

func parseOntologyDBAllowlist(raw string) *dbAllowlist {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	al := &dbAllowlist{
		exactHosts: make(map[string]bool),
	}
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if _, cidr, err := net.ParseCIDR(entry); err == nil {
			al.cidrs = append(al.cidrs, cidr)
			continue
		}
		if ip := net.ParseIP(entry); ip != nil {
			al.ips = append(al.ips, ip)
			continue
		}
		if strings.HasPrefix(entry, "*.") && len(entry) > 2 {
			al.wildcardZones = append(al.wildcardZones, entry[1:]) // 保留前导点 ".domain"
			continue
		}
		al.exactHosts[entry] = true
	}
	return al
}

func (a *dbAllowlist) matchesHost(host string) bool {
	if a == nil {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(host))
	if lower == "" {
		return false
	}
	if a.exactHosts[lower] {
		return true
	}
	for _, suffix := range a.wildcardZones {
		if strings.HasSuffix(lower, suffix) && len(lower) > len(suffix) {
			return true
		}
	}
	if ip := net.ParseIP(lower); ip != nil {
		return a.matchesIP(ip)
	}
	return false
}

func (a *dbAllowlist) matchesIP(ip net.IP) bool {
	if a == nil || ip == nil {
		return false
	}
	for _, allowed := range a.ips {
		if allowed.Equal(ip) {
			return true
		}
	}
	for _, cidr := range a.cidrs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// IsOntologyDBAllowlisted 检查目标主机名或 IP 是否命中 SSRF_WHITELIST 或 WEKNORA_ONTOLOGY_DB_ALLOWLIST。
func IsOntologyDBAllowlisted(host string) bool {
	if utils.IsSSRFWhitelisted(host) {
		return true
	}
	al := parseOntologyDBAllowlist(os.Getenv(EnvOntologyDBAllowlist))
	return al.matchesHost(host)
}

// SafeDBDialContext 为外部业务数据库连接提供带 SSRF 防护与 DNS 固定（Pinning）的 TCP 拨号器。
// 命中 SSRF_WHITELIST 或 WEKNORA_ONTOLOGY_DB_ALLOWLIST 的主机仅放行私有地址/主机名限制，
// 仍强制执行非数据库高危端口拦截与 DNS IP 固定（Pinning）。
func SafeDBDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid database address %s: %w", addr, err)
	}
	if restrictedNonDBPorts[port] {
		return nil, fmt.Errorf("database connection blocked: port %s is restricted", port)
	}

	timeout := utils.OutboundDialTimeout()
	al := parseOntologyDBAllowlist(os.Getenv(EnvOntologyDBAllowlist))
	hostAllowed := utils.IsSSRFWhitelisted(host) || al.matchesHost(host)

	if !hostAllowed {
		if err := utils.CheckDialWhitelistOnly(host); err != nil {
			return nil, fmt.Errorf("database connection blocked: %w", err)
		}

		hostLower := strings.ToLower(strings.TrimSpace(host))
		if restrictedDBHostnames[hostLower] {
			return nil, fmt.Errorf("database connection blocked: hostname %s is restricted", host)
		}
		for _, suffix := range restrictedDBHostSuffixes {
			if strings.HasSuffix(hostLower, suffix) {
				return nil, fmt.Errorf("database connection blocked: hostname suffix %s is restricted", suffix)
			}
		}
	}

	var ips []net.IPAddr
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IPAddr{{IP: ip}}
	} else {
		ips, err = dbLookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("DNS resolution failed for %s: %w", host, err)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("DNS resolution returned no addresses for %s", host)
		}
	}

	if !hostAllowed {
		for _, ipAddr := range ips {
			if utils.IsPublicIP(ipAddr.IP) || al.matchesIP(ipAddr.IP) || utils.IsSSRFWhitelisted(ipAddr.IP.String()) {
				continue
			}
			return nil, fmt.Errorf("database connection blocked: %s resolves to restricted IP %s", host, ipAddr.IP.String())
		}
	}

	var lastErr error
	for _, ipAddr := range ips {
		pinnedAddr := net.JoinHostPort(ipAddr.String(), port)
		conn, dialErr := dbDialRaw(ctx, network, pinnedAddr, timeout)
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}
