package netx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/store"
)

func bridgeClient(t *testing.T, b *ProxyBridge, tlsServer *httptest.Server) *http.Client {
	t.Helper()
	var rawProxy string
	for _, entry := range b.Env() {
		if v, ok := strings.CutPrefix(entry, "HTTPS_PROXY="); ok {
			rawProxy = v
		}
	}
	if rawProxy == "" {
		t.Fatalf("missing HTTPS_PROXY in %v", b.Env())
	}
	proxyURL, err := url.Parse(rawProxy)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{
		Proxy: http.ProxyURL(proxyURL),
	}
	if tlsServer != nil {
		pool := x509.NewCertPool()
		pool.AddCert(tlsServer.Certificate())
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

func bridgeGet(t *testing.T, client *http.Client, targetURL string) (string, error) {
	t.Helper()
	resp, err := client.Get(targetURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return string(body), errors.New(resp.Status)
	}
	return string(body), nil
}

func TestProxyBridgeDirectAndManualProxies(t *testing.T) {
	plain := httptest.NewServer(okHandler("plain"))
	defer plain.Close()
	secure := httptest.NewTLSServer(okHandler("secure"))
	defer secure.Close()

	t.Run("system direct", func(t *testing.T) {
		c := SystemContext(WithSystemProxy(func(*url.URL) (*url.URL, error) { return nil, nil }), tlsOption(secure))
		b, err := c.StartProxyBridge(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		cl := bridgeClient(t, b, secure)
		if body, err := bridgeGet(t, cl, plain.URL); err != nil || body != "plain" {
			t.Fatalf("plain: %q %v", body, err)
		}
		if body, err := bridgeGet(t, cl, secure.URL); err != nil || body != "secure" {
			t.Fatalf("secure: %q %v", body, err)
		}
		if b.Err() != nil {
			t.Fatalf("unexpected bridge error: %v", b.Err())
		}
	})

	for _, auth := range []bool{false, true} {
		name := "manual http"
		if auth {
			name += " with auth"
		}
		t.Run(name, func(t *testing.T) {
			user, pass := "", ""
			var creds *Credentials
			if auth {
				user, pass = "fixture-user", "fixture-secret-pass"
				creds = &Credentials{Username: user, Password: pass}
			}
			proxy := newHTTPProxy(t, user, pass)
			host, port := proxy.addr()
			c, err := NewContext(manualConfig(store.ProxyModeHTTP, host, port, auth), creds, tlsOption(secure))
			if err != nil {
				t.Fatal(err)
			}
			b, err := c.StartProxyBridge(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			for _, env := range b.Env() {
				if auth && (strings.Contains(env, user) || strings.Contains(env, pass)) {
					t.Fatalf("real proxy credential leaked into subprocess env: %q", env)
				}
			}
			cl := bridgeClient(t, b, secure)
			if body, err := bridgeGet(t, cl, plain.URL); err != nil || body != "plain" {
				t.Fatalf("plain: %q %v", body, err)
			}
			if body, err := bridgeGet(t, cl, secure.URL); err != nil || body != "secure" {
				t.Fatalf("secure: %q %v", body, err)
			}
			if proxy.forwarded.Load() != 1 || proxy.connects.Load() != 1 {
				t.Fatalf("proxy saw forwarded=%d connects=%d", proxy.forwarded.Load(), proxy.connects.Load())
			}
		})
	}

	for _, auth := range []bool{false, true} {
		name := "manual socks5"
		if auth {
			name += " with auth"
		}
		t.Run(name, func(t *testing.T) {
			user, pass := "", ""
			var creds *Credentials
			if auth {
				user, pass = "fixture-user", "fixture-secret-pass"
				creds = &Credentials{Username: user, Password: pass}
			}
			proxy := newSOCKSProxy(t, user, pass)
			host, port := proxy.addr()
			c, err := NewContext(manualConfig(store.ProxyModeSOCKS5, host, port, auth), creds, tlsOption(secure))
			if err != nil {
				t.Fatal(err)
			}
			b, err := c.StartProxyBridge(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			for _, env := range b.Env() {
				if auth && (strings.Contains(env, user) || strings.Contains(env, pass)) {
					t.Fatalf("real proxy credential leaked into subprocess env: %q", env)
				}
			}
			cl := bridgeClient(t, b, secure)
			if body, err := bridgeGet(t, cl, secure.URL); err != nil || body != "secure" {
				t.Fatalf("secure: %q %v", body, err)
			}
			if proxy.connects.Load() != 1 {
				t.Fatalf("socks connects = %d", proxy.connects.Load())
			}
		})
	}
}

func TestProxyBridgePerTargetSystemRouting(t *testing.T) {
	httpUpstream := newHTTPProxy(t, "", "")
	httpHost, httpPort := httpUpstream.addr()
	socksUpstream := newSOCKSProxy(t, "", "")
	socksHost, socksPort := socksUpstream.addr()

	targetHTTP := httptest.NewTLSServer(okHandler("via-http"))
	defer targetHTTP.Close()
	targetSOCKS := httptest.NewTLSServer(okHandler("via-socks"))
	defer targetSOCKS.Close()
	targetDirect := httptest.NewTLSServer(okHandler("via-direct"))
	defer targetDirect.Close()

	httpAddr := hostPort(t, targetHTTP.URL)
	socksAddr := hostPort(t, targetSOCKS.URL)
	c := SystemContext(WithSystemProxy(func(target *url.URL) (*url.URL, error) {
		switch target.Host {
		case httpAddr:
			return &url.URL{Scheme: "http", Host: net_JoinHostPort(httpHost, httpPort)}, nil
		case socksAddr:
			return &url.URL{Scheme: "socks5", Host: net_JoinHostPort(socksHost, socksPort)}, nil
		default:
			return nil, nil
		}
	}))
	b, err := c.StartProxyBridge(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	for _, tc := range []struct {
		srv  *httptest.Server
		want string
	}{
		{targetHTTP, "via-http"},
		{targetSOCKS, "via-socks"},
		{targetDirect, "via-direct"},
	} {
		cl := bridgeClient(t, b, tc.srv)
		if body, err := bridgeGet(t, cl, tc.srv.URL); err != nil || body != tc.want {
			t.Fatalf("%s: got %q, %v", tc.want, body, err)
		}
	}
	if httpUpstream.connects.Load() != 1 || socksUpstream.connects.Load() != 1 {
		t.Fatalf("upstream connects http=%d socks=%d", httpUpstream.connects.Load(), socksUpstream.connects.Load())
	}
}

func TestProxyBridgeFailuresAndFailClosed(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "ok")
	}))
	defer target.Close()

	t.Run("blocked context fails before listen", func(t *testing.T) {
		defer Configure(SystemContext())
		Block(ErrCredentialsUnavailable)
		if _, err := StartProxyBridge(context.Background()); !errors.Is(err, ErrCredentialsUnavailable) {
			t.Fatalf("err = %v, want ErrCredentialsUnavailable", err)
		}
	})

	t.Run("system proxy resolution error fails closed", func(t *testing.T) {
		boom := errors.New("system proxy: PAC failed")
		c := SystemContext(WithSystemProxy(func(*url.URL) (*url.URL, error) { return nil, boom }))
		b, err := c.StartProxyBridge(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		cl := bridgeClient(t, b, target)
		if _, err := bridgeGet(t, cl, target.URL); err == nil {
			t.Fatal("request succeeded despite system proxy error")
		}
		if !errors.Is(b.Err(), boom) {
			t.Fatalf("bridge err = %v, want %v", b.Err(), boom)
		}
	})

	t.Run("manual http auth failure", func(t *testing.T) {
		proxy := newHTTPProxy(t, "fixture-user", "correct-password")
		host, port := proxy.addr()
		bad := &Credentials{Username: "fixture-user", Password: "wrong-password"}
		c, _ := NewContext(manualConfig(store.ProxyModeHTTP, host, port, true), bad)
		b, err := c.StartProxyBridge(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		cl := bridgeClient(t, b, target)
		if _, err := bridgeGet(t, cl, target.URL); err == nil {
			t.Fatal("request succeeded with wrong HTTP proxy password")
		}
		if !errors.Is(b.Err(), ErrAuthenticationFailed) || strings.Contains(b.Err().Error(), "wrong-password") {
			t.Fatalf("bridge err = %v", b.Err())
		}
	})

	t.Run("manual socks5 auth failure", func(t *testing.T) {
		proxy := newSOCKSProxy(t, "fixture-user", "correct-password")
		host, port := proxy.addr()
		bad := &Credentials{Username: "fixture-user", Password: "wrong-password"}
		c, _ := NewContext(manualConfig(store.ProxyModeSOCKS5, host, port, true), bad)
		b, err := c.StartProxyBridge(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		cl := bridgeClient(t, b, target)
		if _, err := bridgeGet(t, cl, target.URL); err == nil {
			t.Fatal("request succeeded with wrong SOCKS5 proxy password")
		}
		if !errors.Is(b.Err(), ErrAuthenticationFailed) || strings.Contains(b.Err().Error(), "wrong-password") {
			t.Fatalf("bridge err = %v", b.Err())
		}
	})

	t.Run("unavailable manual proxy fails closed", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		host, port := hostPortOf(ln.Addr().String())
		_ = ln.Close()
		for _, mode := range []store.ProxyMode{store.ProxyModeHTTP, store.ProxyModeSOCKS5} {
			c, _ := NewContext(manualConfig(mode, host, port, false), nil)
			b, err := c.StartProxyBridge(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			cl := bridgeClient(t, b, target)
			if _, err := bridgeGet(t, cl, target.URL); err == nil {
				b.Close()
				t.Fatalf("%s: request succeeded with closed proxy", mode)
			}
			if !errors.Is(b.Err(), ErrConnectionFailed) {
				b.Close()
				t.Fatalf("%s: bridge err = %v, want ErrConnectionFailed", mode, b.Err())
			}
			b.Close()
		}
	})

	if hits.Load() != 0 {
		t.Fatalf("target was reached directly %d times", hits.Load())
	}
}

func TestProxyBridgeRejectsUnauthorizedAndSelfLoop(t *testing.T) {
	c := SystemContext(WithSystemProxy(func(*url.URL) (*url.URL, error) { return nil, nil }))
	b, err := c.StartProxyBridge(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// Unauthenticated request directly to the loopback bridge must get 407.
	unauthURL := &url.URL{Scheme: "http", Host: b.addr}
	unauthClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(unauthURL)}}
	resp, err := unauthClient.Get("http://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("unauthenticated status = %d, want 407", resp.StatusCode)
	}
	if b.Err() != nil {
		t.Fatalf("unauthorized local probe polluted bridge error: %v", b.Err())
	}

	// Authorized self-loop CONNECT must get 400.
	conn, err := net.Dial("tcp", b.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "CONNECT "+b.addr+" HTTP/1.1\r\nHost: "+b.addr+"\r\nProxy-Authorization: "+b.auth+"\r\n\r\n")
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(buf[:n]), "HTTP/1.1 400") {
		t.Fatalf("self-loop reply = %q, want 400", string(buf[:n]))
	}
}

func TestProxyBridgeCloseTearsDownActiveTunnel(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		<-block
	}()

	c := SystemContext(WithSystemProxy(func(*url.URL) (*url.URL, error) { return nil, nil }))
	b, err := c.StartProxyBridge(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("tcp", b.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	target := ln.Addr().String()
	_, _ = io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\nProxy-Authorization: "+b.auth+"\r\n\r\n")
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil || !strings.HasPrefix(string(buf[:n]), "HTTP/1.1 200") {
		t.Fatalf("connect reply = %q, %v", string(buf[:n]), err)
	}

	done := make(chan struct{})
	go func() {
		_ = b.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close blocked on active tunnel")
	}
}
