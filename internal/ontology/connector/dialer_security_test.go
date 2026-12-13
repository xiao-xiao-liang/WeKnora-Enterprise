package connector

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestSafeDBDialContext_StrictSSRFVectors(t *testing.T) {
	origLookup := dbLookupIPAddr
	origDial := dbDialRaw
	origDBAllowlist, hadDBAllowlist := os.LookupEnv(EnvOntologyDBAllowlist)
	origSSRFWhitelist, hadSSRFWhitelist := os.LookupEnv("SSRF_WHITELIST")
	t.Cleanup(func() {
		dbLookupIPAddr = origLookup
		dbDialRaw = origDial
		if hadDBAllowlist {
			_ = os.Setenv(EnvOntologyDBAllowlist, origDBAllowlist)
		} else {
			_ = os.Unsetenv(EnvOntologyDBAllowlist)
		}
		if hadSSRFWhitelist {
			_ = os.Setenv("SSRF_WHITELIST", origSSRFWhitelist)
		} else {
			_ = os.Unsetenv("SSRF_WHITELIST")
		}
		utils.ResetSSRFWhitelistForTest()
	})

	_ = os.Unsetenv(EnvOntologyDBAllowlist)
	_ = os.Unsetenv("SSRF_WHITELIST")
	utils.ResetSSRFWhitelistForTest()

	dialCount := 0
	dbDialRaw = func(_ context.Context, _ string, _ string, _ time.Duration) (net.Conn, error) {
		dialCount++
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}

	dnsRecords := map[string][]net.IPAddr{
		"mixed-private.example.com": {
			{IP: net.ParseIP("93.184.216.34")},
			{IP: net.ParseIP("10.0.0.1")},
		},
		"mixed-metadata.example.com": {
			{IP: net.ParseIP("93.184.216.34")},
			{IP: net.ParseIP("169.254.169.254")},
		},
	}
	dbLookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if ip := net.ParseIP(host); ip != nil {
			return []net.IPAddr{{IP: ip}}, nil
		}
		if ips, ok := dnsRecords[host]; ok {
			return ips, nil
		}
		return nil, fmt.Errorf("unexpected DNS lookup for %s", host)
	}

	blockedTargets := []string{
		// IPv4 环回与未指定地址
		"127.0.0.1:5432",
		"127.0.0.2:3306",
		"0.0.0.0:5432",
		// 云元数据与链路本地地址
		"169.254.169.254:5432",
		"169.254.169.254:3306",
		"169.254.170.2:5432",
		// RFC1918 私网与 CGNAT
		"10.0.0.1:5432",
		"172.16.0.1:3306",
		"192.168.1.1:5432",
		"100.64.0.1:5432",
		// IPv6 环回、未指定、链路本地与 ULA
		"[::1]:5432",
		"[::]:5432",
		"[fe80::1]:5432",
		"[fc00::1]:3306",
		// IPv4 映射 IPv6 绕过变体
		"[::ffff:127.0.0.1]:5432",
		"[::ffff:169.254.169.254]:5432",
		"[::ffff:10.0.0.1]:3306",
		// 受限主机名与后缀
		"localhost:5432",
		"localhost.localdomain:3306",
		"metadata.google.internal:5432",
		"metadata.goog:5432",
		"instance-data:5432",
		"db.local:5432",
		"pg.internal:5432",
		"app.localhost:3306",
		// 混合 DNS 解析（包含任意受限 IP 必须整条拒绝）
		"mixed-private.example.com:5432",
		"mixed-metadata.example.com:3306",
	}
	for _, target := range blockedTargets {
		_, err := SafeDBDialContext(context.Background(), "tcp", target)
		require.Error(t, err, "expected SSRF target %s to be blocked", target)
	}

	restrictedPorts := []string{"22", "23", "25", "445", "3389", "6379", "27017", "9200", "2379", "2380", "8500", "4001"}
	for _, port := range restrictedPorts {
		target := net.JoinHostPort("93.184.216.34", port)
		_, err := SafeDBDialContext(context.Background(), "tcp", target)
		require.Error(t, err, "expected restricted port target %s to be blocked", target)
	}

	require.Zero(t, dialCount, "blocked targets must never trigger raw TCP dial")
}

func TestConnectionConfig_StringRedactsPassword(t *testing.T) {
	secret := "DbSecret#2026!@"
	cfg := ConnectionConfig{
		Host:     "db.example.com",
		Port:     5432,
		Database: "analytics",
		Username: "ro_user",
		Password: secret,
		SSLMode:  "require",
	}

	for _, verb := range []string{"%s", "%v", "%+v", "%#v"} {
		rendered := fmt.Sprintf(verb, cfg)
		require.Contains(t, rendered, "[REDACTED]", "format %s must redact non-empty password", verb)
		require.NotContains(t, rendered, secret, "format %s must never expose plaintext password", verb)
	}

	emptyCfg := ConnectionConfig{
		Host:     "db.example.com",
		Port:     5432,
		Database: "analytics",
		Username: "ro_user",
	}
	for _, verb := range []string{"%s", "%v", "%+v", "%#v"} {
		rendered := fmt.Sprintf(verb, emptyCfg)
		require.NotContains(t, rendered, "[REDACTED]", "empty password should not show [REDACTED] for %s", verb)
	}
}
