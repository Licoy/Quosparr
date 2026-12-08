package gemini

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/netx"
	"github.com/licoy/quosparr/internal/store"
)

const sampleAGYUsage = `{
  "conversation_id":"", "status":"SUCCESS", "response":"", "duration_seconds":0, "num_turns":0,
  "command":{"name":"usage","data":{"description":"","groups":[
    {"name":"Gemini Models","buckets":[
      {"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.9323641657829285,"reset_time":"2026-12-08T06:03:55Z"},
      {"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.7691792845726013,"reset_time":"2026-12-01T11:03:55Z"}]},
    {"name":"Claude and GPT models","buckets":[
      {"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"},
      {"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","disabled":true}]},
    {"name":"Gemini 4 Argon","buckets":[
      {"id":"gemini-argon-wtu-weekly","name":"Weekly Limit Remaining","window":"weekly","reset_time":"2026-12-08T06:03:55Z"}]}
  ]}}}`

func TestParseAGYQuota(t *testing.T) {
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	snapshot, err := parseAGYQuota([]byte(sampleAGYUsage), now)
	if err != nil || snapshot.Source != SourceAGY || snapshot.Tier.Kind != TierUnknown || !snapshot.UpdatedAt.Equal(now) {
		t.Fatalf("snapshot = %+v, err = %v", snapshot, err)
	}
	buckets := snapshot.Buckets
	if len(buckets) != 4 {
		t.Fatalf("buckets = %+v", buckets)
	}
	target := time.Date(2026, 12, 8, 6, 3, 55, 0, time.UTC)
	if bucket := buckets[0]; bucket.Family != FamilyGemini || bucket.Window != WindowWeekly || bucket.Group != "Gemini Models" ||
		bucket.DisplayName != "Weekly Limit Remaining" || bucket.RemainingFraction != 0.9323641657829285 ||
		bucket.ResetAt == nil || !bucket.ResetAt.Equal(target) {
		t.Fatalf("Gemini weekly bucket = %+v", bucket)
	}
	if buckets[1].Window != WindowFiveHour || buckets[2].Family != FamilyClaude || buckets[2].ResetAt != nil ||
		buckets[3].Family != FamilyArgon || buckets[3].RemainingFraction != 0 {
		t.Fatalf("5-hour, Claude, or exhausted Argon bucket was misread: %+v", buckets)
	}
}

func TestParseAGYQuotaRejectsInvalidResults(t *testing.T) {
	for name, tc := range map[string]struct {
		raw string
		err error
	}{
		"invalid JSON":      {`{"unfinished":`, ErrQuotaParse},
		"model response":    {`{"status":"SUCCESS","num_turns":1,"response":"57%"}`, ErrQuotaParse},
		"no quota":          {`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`, ErrQuotaParse},
		"negative fraction": {strings.Replace(sampleAGYUsage, `0.9323641657829285`, `-1`, 1), ErrQuotaParse},
		"bad reset time":    {strings.Replace(sampleAGYUsage, `2026-12-08T06:03:55Z`, `tomorrow`, 1), ErrQuotaParse},
		"authentication":    {`{"status":"ERROR","error":"Authentication required"}`, ErrAuthenticationRequired},
		"generic error":     {`{"status":"ERROR","error":"token=private"}`, ErrAGYQuota},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseAGYQuota([]byte(tc.raw), time.Time{})
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
		})
	}
}

func TestAGYPathFindsDefaultInstallWithoutPATH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "")
	t.Setenv("LOCALAPPDATA", "")
	path := filepath.Join(home, ".local", "bin", "agy")
	if runtime.GOOS == "windows" {
		path = filepath.Join(home, "AppData", "Local", "agy", "bin", "agy.exe")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if found := AGYPath(home); found != path {
		t.Fatalf("AGYPath = %q, want %q", found, path)
	}
}

func TestAGYEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"AGY_ADC_AUTH=true",
		"GEMINI_API_KEY=secret",
		"ANTIGRAVITY_GEMINI_DIR=/tmp/alt",
		"agy_cli_disable_auto_update=false",
		"AGY_CLI_DISABLE_AUTO_UPDATE=1",
		"http_proxy=http://127.0.0.1:1",
		"HTTPS_PROXY=http://127.0.0.1:2",
		"all_proxy=socks5://127.0.0.1:3",
		"NO_PROXY=*",
		"KEEP_ME=ok",
	}
	extra := []string{"HTTPS_PROXY=http://bridge", "NO_PROXY=127.0.0.1"}
	got := agyEnv(base, extra)

	disableCount := 0
	keepOK := false
	bridgeProxy := false
	for _, kv := range got {
		name, val, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "AGY_ADC_AUTH", "GEMINI_API_KEY", "ANTIGRAVITY_GEMINI_DIR", "HTTP_PROXY", "ALL_PROXY":
			t.Fatalf("stripped env var leaked: %q", kv)
		case "AGY_CLI_DISABLE_AUTO_UPDATE":
			disableCount++
			if name != "AGY_CLI_DISABLE_AUTO_UPDATE" || val != "true" {
				t.Fatalf("auto-update env = %q, want AGY_CLI_DISABLE_AUTO_UPDATE=true", kv)
			}
		case "HTTPS_PROXY":
			if val != "http://bridge" {
				t.Fatalf("unexpected HTTPS_PROXY = %q", kv)
			}
			bridgeProxy = true
		case "KEEP_ME":
			keepOK = val == "ok"
		}
	}
	if disableCount != 1 {
		t.Fatalf("AGY_CLI_DISABLE_AUTO_UPDATE occurrences = %d, want 1", disableCount)
	}
	if !keepOK || !bridgeProxy {
		t.Fatalf("expected preserved and extra vars in %v", got)
	}
}

func TestReadAGYQuotaUsesReadOnlyCommand(t *testing.T) {
	t.Setenv("AGY_ADC_AUTH", "true")
	t.Setenv("GEMINI_API_KEY", "synthetic-value")
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", t.TempDir())
	t.Setenv("agy_cli_disable_auto_update", "false")
	for _, tc := range []struct {
		version string
		args    string
	}{
		{"1.5.21", `--settings {"disableSlashCommands":false} -p /usage --output-format json`},
		{"1.5.22", `usage --output-format json`},
	} {
		t.Run(tc.version, func(t *testing.T) {
			path := fakeAGY(t, `
if [ "${AGY_CLI_DISABLE_AUTO_UPDATE}" != "true" ]; then
  exit 11
fi
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
  printf '%s\n' '`+tc.version+`'
  exit 0
fi
if [ "$*" != '`+tc.args+`' ] || [ -n "${AGY_ADC_AUTH}${GEMINI_API_KEY}${ANTIGRAVITY_GEMINI_DIR}" ]; then
  exit 1
fi
/bin/cat <<'JSON'
`+sampleAGYUsage+`
JSON`)
			snapshot, err := ReadAGYQuota(context.Background(), path, time.Now())
			if err != nil || len(snapshot.Buckets) != 4 {
				t.Fatalf("snapshot = %+v, err = %v", snapshot, err)
			}
		})
	}
}

func TestReadAGYQuotaRejectsOldVersionBeforeUsage(t *testing.T) {
	for _, version := range []string{"1.1.10", "1.1.11", "1.5.7"} {
		t.Run(version, func(t *testing.T) {
			path := fakeAGY(t, `
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
  printf '%s\n' '`+version+`'
  exit 0
fi
exit 9`)
			if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAGYUnavailable) {
				t.Fatalf("error = %v, want ErrAGYUnavailable", err)
			}
		})
	}
}

func TestReadAGYQuotaBoundsAndSanitizesCLI(t *testing.T) {
	t.Run("context deadline", func(t *testing.T) {
		path := fakeAGY(t, `exec /bin/sleep 5`)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := ReadAGYQuota(ctx, path, time.Now()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
	})
	t.Run("output limit", func(t *testing.T) {
		path := fakeAGY(t, `exec /usr/bin/head -c 262144 /dev/zero`)
		if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAGYQuota) {
			t.Fatalf("error = %v, want ErrAGYQuota", err)
		}
	})
	t.Run("CLI error", func(t *testing.T) {
		path := fakeAGY(t, `printf '%s\n' 'token=private' >&2; exit 1`)
		if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAGYQuota) || strings.Contains(err.Error(), "private") {
			t.Fatalf("error = %v, want sanitized ErrAGYQuota", err)
		}
	})
	t.Run("sign in required", func(t *testing.T) {
		path := fakeAGY(t, `
if [ "$1" = "--version" ]; then
  printf '1.5.21\n'
  exit 0
fi
printf '%s\n' "Error: authentication required. Run 'agy' to log in, then retry." >&2
exit 1`)
		if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAuthenticationRequired) {
			t.Fatalf("error = %v, want ErrAuthenticationRequired", err)
		}
	})
}

func fakeAGY(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake agy uses a POSIX executable script")
	}
	path := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadAGYQuotaRoutesThroughNetxProxy(t *testing.T) {
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:1")
	t.Setenv("no_proxy", "*")

	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, sampleAGYUsage)
	}))
	defer target.Close()

	caPath := filepath.Join(t.TempDir(), "ca.pem")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: target.Certificate().Raw})
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	const proxyUser, proxyPass = "proxy-user", "proxy-secret-pass"
	_, targetPort, _ := net.SplitHostPort(target.Listener.Addr().String())
	targetURL := "https://example.com:" + targetPort
	proxy, connects := newTestConnectProxy(t, proxyUser, proxyPass, "example.com:"+targetPort, target.Listener.Addr().String())
	host, portStr, _ := net.SplitHostPort(proxy.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	t.Setenv("QUOSPARR_TEST_AGY_HELPER", "1")
	t.Setenv("QUOSPARR_TEST_AGY_TARGET", targetURL)
	t.Setenv("QUOSPARR_TEST_AGY_CA", caPath)
	t.Setenv("QUOSPARR_TEST_AGY_FORBID", proxyPass)
	path := fakeAGY(t, `exec "`+os.Args[0]+`" -test.run=^TestAGYProxyHelper$ -- "$@"`)

	t.Run("routes HTTPS via authenticated manual proxy without leaking password", func(t *testing.T) {
		cfg := store.NetworkProxyConfiguration{
			Mode: store.ProxyModeHTTP, Host: host, Port: port,
			UsesAuthentication: true, CredentialID: "0F1E2D3C-4B5A-6978-8899-AABBCCDDEEFF",
		}
		nctx, err := netx.NewContext(cfg, &netx.Credentials{Username: proxyUser, Password: proxyPass})
		if err != nil {
			t.Fatal(err)
		}
		ctx := netx.WithContext(context.Background(), nctx)
		snapshot, err := ReadAGYQuota(ctx, path, time.Now())
		if err != nil || len(snapshot.Buckets) != 4 {
			t.Fatalf("snapshot = %+v, err = %v", snapshot, err)
		}
		if connects.Load() != 1 {
			t.Fatalf("upstream proxy connects = %d, want 1", connects.Load())
		}
	})

	t.Run("surfaces upstream proxy authentication failure", func(t *testing.T) {
		cfg := store.NetworkProxyConfiguration{
			Mode: store.ProxyModeHTTP, Host: host, Port: port,
			UsesAuthentication: true, CredentialID: "0F1E2D3C-4B5A-6978-8899-AABBCCDDEEFF",
		}
		nctx, err := netx.NewContext(cfg, &netx.Credentials{Username: proxyUser, Password: "wrong-password"})
		if err != nil {
			t.Fatal(err)
		}
		ctx := netx.WithContext(context.Background(), nctx)
		if _, err := ReadAGYQuota(ctx, path, time.Now()); !errors.Is(err, netx.ErrAuthenticationFailed) {
			t.Fatalf("error = %v, want netx.ErrAuthenticationFailed", err)
		}
	})

	t.Run("blocked netx fails closed without invoking agy", func(t *testing.T) {
		netx.Block(netx.ErrCredentialsUnavailable)
		defer netx.Configure(netx.SystemContext())
		marker := filepath.Join(t.TempDir(), "ran")
		blockedPath := fakeAGY(t, `printf 'ran' > "`+marker+`"; exit 0`)
		if _, err := ReadAGYQuota(context.Background(), blockedPath, time.Now()); !errors.Is(err, netx.ErrCredentialsUnavailable) {
			t.Fatalf("error = %v, want netx.ErrCredentialsUnavailable", err)
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("agy was executed while netx was blocked: %v", err)
		}
	})
}

func TestAGYProxyHelper(t *testing.T) {
	if os.Getenv("QUOSPARR_TEST_AGY_HELPER") != "1" {
		return
	}
	var args []string
	for i, arg := range os.Args {
		if arg == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) == 1 && args[0] == "--version" {
		_, _ = io.WriteString(os.Stdout, "1.5.24\n")
		os.Exit(0)
	}
	for _, forbidden := range []string{"https_proxy", "http_proxy", "ALL_PROXY", "all_proxy", "no_proxy"} {
		if os.Getenv(forbidden) != "" {
			_, _ = io.WriteString(os.Stderr, "unexpected inherited proxy var "+forbidden+"\n")
			os.Exit(2)
		}
	}
	if secret := os.Getenv("QUOSPARR_TEST_AGY_FORBID"); secret != "" {
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "QUOSPARR_TEST_AGY_FORBID=") {
				continue
			}
			if strings.Contains(kv, secret) {
				_, _ = io.WriteString(os.Stderr, "real proxy credential leaked to subprocess env\n")
				os.Exit(3)
			}
		}
	}
	caPEM, err := os.ReadFile(os.Getenv("QUOSPARR_TEST_AGY_CA"))
	if err != nil {
		os.Exit(4)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		os.Exit(5)
	}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
		Timeout: 5 * time.Second,
	}
	resp, err := client.Get(os.Getenv("QUOSPARR_TEST_AGY_TARGET"))
	if err != nil {
		_, _ = io.WriteString(os.Stderr, err.Error()+"\n")
		os.Exit(6)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		os.Exit(7)
	}
	_, _ = os.Stdout.Write(body)
	os.Exit(0)
}

func newTestConnectProxy(t *testing.T, user, pass, wantHost, dialAddr string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var connects atomic.Int32
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect || r.Host != wantHost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		upstream, err := net.Dial("tcp", dialAddr)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		hj := w.(http.Hijacker)
		client, _, err := hj.Hijack()
		if err != nil {
			_ = upstream.Close()
			return
		}
		connects.Add(1)
		_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		var wg sync.WaitGroup
		wg.Add(2)
		cp := func(dst, src net.Conn) {
			defer wg.Done()
			_, _ = io.Copy(dst, src)
		}
		go cp(client, upstream)
		go cp(upstream, client)
		wg.Wait()
		_ = client.Close()
		_ = upstream.Close()
	}))
	t.Cleanup(srv.Close)
	return srv, &connects
}
