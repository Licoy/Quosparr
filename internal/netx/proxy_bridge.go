package netx

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/licoy/quosparr/internal/store"
)

const (
	bridgeUser          = "quosparr"
	bridgeNoProxy       = "127.0.0.1,localhost,::1"
	bridgeHeaderTimeout = 10 * time.Second
)

var (
	errBridgeUpstreamConnect = errors.New("network proxy tunnel failed")
	errBridgeUnsupported     = errors.New("unsupported network proxy scheme")
)

// ProxyBridge exposes a temporary loopback HTTP proxy backed by a netx Context
// so external subprocesses follow Quosparr's proxy settings without ever
// receiving real proxy credentials.
type ProxyBridge struct {
	netCtx *Context
	ln     net.Listener
	server *http.Server
	auth   string
	addr   string
	rawURL string
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	first  error
	conns  map[net.Conn]struct{}
	closed bool

	wg sync.WaitGroup
}

// StartProxyBridge resolves the network context for ctx and starts a loopback
// proxy bridge on 127.0.0.1:0. A blocked or unready proxy fails immediately.
func StartProxyBridge(ctx context.Context) (*ProxyBridge, error) {
	c, err := Resolve(ctx)
	if err != nil {
		return nil, err
	}
	return c.StartProxyBridge(ctx)
}

// StartProxyBridge starts a loopback HTTP proxy on 127.0.0.1:0 that routes
// connections through c. Call Close when the subprocess exits.
func (c *Context) StartProxyBridge(ctx context.Context) (*ProxyBridge, error) {
	if c == nil {
		return nil, ErrNotReady
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	bridgeCtx, cancel := context.WithCancel(ctx)
	addr := ln.Addr().String()
	b := &ProxyBridge{
		netCtx: c,
		ln:     ln,
		auth:   "Basic " + base64.StdEncoding.EncodeToString([]byte(bridgeUser+":"+token)),
		addr:   addr,
		rawURL: (&url.URL{Scheme: "http", User: url.UserPassword(bridgeUser, token), Host: addr}).String(),
		ctx:    bridgeCtx,
		cancel: cancel,
		conns:  map[net.Conn]struct{}{},
	}
	b.server = &http.Server{
		Handler:           http.HandlerFunc(b.serveHTTP),
		ReadHeaderTimeout: bridgeHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return bridgeCtx },
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go func() { _ = b.server.Serve(ln) }()
	return b, nil
}

// Env returns the proxy environment variables for the subprocess.
func (b *ProxyBridge) Env() []string {
	return []string{
		"HTTP_PROXY=" + b.rawURL,
		"HTTPS_PROXY=" + b.rawURL,
		"NO_PROXY=" + bridgeNoProxy,
	}
}

// Err returns the first upstream proxy error observed by the bridge, if any.
func (b *ProxyBridge) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.first
}

// Close stops accepting connections, tears down active tunnels, and waits for
// tunnel goroutines to finish.
func (b *ProxyBridge) Close() error {
	b.cancel()
	b.mu.Lock()
	alreadyClosed := b.closed
	b.closed = true
	active := make([]net.Conn, 0, len(b.conns))
	for conn := range b.conns {
		active = append(active, conn)
	}
	clear(b.conns)
	b.mu.Unlock()
	for _, conn := range active {
		_ = conn.Close()
	}
	var err error
	if !alreadyClosed {
		err = b.server.Close()
	}
	b.wg.Wait()
	return err
}

func (b *ProxyBridge) recordErr(err error) {
	if err == nil || b.ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	b.mu.Lock()
	if b.first == nil {
		b.first = err
	}
	b.mu.Unlock()
}

func (b *ProxyBridge) authorized(r *http.Request) bool {
	got := r.Header.Get("Proxy-Authorization")
	return subtle.ConstantTimeCompare([]byte(got), []byte(b.auth)) == 1
}

func (b *ProxyBridge) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if !b.authorized(r) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="quosparr"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		b.handleConnect(w, r)
		return
	}
	b.handleHTTP(w, r)
}

func (b *ProxyBridge) handleConnect(w http.ResponseWriter, r *http.Request) {
	target, ok := b.validTarget(r.Host)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	proxyURL, err := b.netCtx.proxyFunc()(&http.Request{URL: &url.URL{Scheme: "https", Host: target}})
	if err != nil {
		b.recordErr(err)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	upstream, err := b.dialTunnel(r.Context(), proxyURL, target)
	if err != nil {
		if proxyURL != nil {
			b.recordErr(b.mapProxyErr(r.Context(), err))
		}
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	client, rw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	if !b.trackPair(client, upstream) {
		_ = client.Close()
		_ = upstream.Close()
		return
	}
	defer func() {
		b.untrackPair(client, upstream)
		_ = client.Close()
		_ = upstream.Close()
		b.wg.Done()
	}()
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}
	var clientConn net.Conn = client
	if rw != nil && rw.Reader.Buffered() > 0 {
		clientConn = &bufferedConn{Conn: client, r: rw.Reader}
	}
	relayTunnel(clientConn, upstream)
}

func (b *ProxyBridge) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil || (r.URL.Scheme != "http" && r.URL.Scheme != "https") || r.URL.Host == "" || b.isSelfHost(r.URL.Host) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	out.Header.Del("Proxy-Connection")
	resp, err := b.netCtx.Client(WithoutCookies).Transport.RoundTrip(out)
	if err != nil {
		if b.netCtx.cfg.Mode != store.ProxyModeSystem {
			b.recordErr(err)
		} else if proxyURL, pErr := b.netCtx.proxyFunc()(out); pErr != nil {
			b.recordErr(pErr)
		} else if proxyURL != nil {
			b.recordErr(err)
		}
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (b *ProxyBridge) validTarget(raw string) (string, bool) {
	host, port, err := net.SplitHostPort(raw)
	if err != nil || host == "" || port == "" {
		return "", false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	target := net.JoinHostPort(host, port)
	if b.isSelfHost(target) {
		return "", false
	}
	return target, true
}

func (b *ProxyBridge) isSelfHost(hostPort string) bool {
	if hostPort == b.addr {
		return true
	}
	_, selfPort, err := net.SplitHostPort(b.addr)
	if err != nil {
		return false
	}
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil || port != selfPort {
		return false
	}
	return isLoopbackHost(host)
}

func (b *ProxyBridge) dialTunnel(ctx context.Context, proxyURL *url.URL, target string) (net.Conn, error) {
	timeout := Standard.requestTimeout()
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	if proxyURL == nil {
		return dialer.DialContext(ctx, "tcp", target)
	}
	switch strings.ToLower(proxyURL.Scheme) {
	case "http", "https":
		return b.dialHTTPProxy(ctx, dialer, timeout, proxyURL, target)
	case "socks5", "socks5h":
		return b.dialSOCKS5Proxy(ctx, dialer, timeout, proxyURL, target)
	default:
		return nil, errBridgeUnsupported
	}
}

func (b *ProxyBridge) dialHTTPProxy(ctx context.Context, dialer *net.Dialer, timeout time.Duration, proxyURL *url.URL, target string) (net.Conn, error) {
	defaultPort := "80"
	if strings.EqualFold(proxyURL.Scheme, "https") {
		defaultPort = "443"
	}
	rawConn, err := dialer.DialContext(ctx, "tcp", proxyAddress(proxyURL, defaultPort))
	if err != nil {
		return nil, err
	}
	conn := rawConn
	stop := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	if strings.EqualFold(proxyURL.Scheme, "https") {
		var tlsCfg *tls.Config
		if b.netCtx.tlsConfig != nil {
			tlsCfg = b.netCtx.tlsConfig.Clone()
		} else {
			tlsCfg = &tls.Config{}
		}
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = proxyURL.Hostname()
		}
		tlsConn := tls.Client(conn, tlsCfg)
		hsCtx, cancel := context.WithTimeout(ctx, timeout)
		err = tlsConn.HandshakeContext(hsCtx)
		cancel()
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		conn = tlsConn
	}
	if err := setHandshakeDeadline(ctx, conn, timeout); err != nil {
		_ = conn.Close()
		return nil, err
	}
	var req strings.Builder
	req.WriteString("CONNECT ")
	req.WriteString(target)
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(target)
	req.WriteString("\r\n")
	if proxyURL.User != nil {
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		req.WriteString("Proxy-Authorization: Basic ")
		req.WriteString(base64.StdEncoding.EncodeToString([]byte(user + ":" + pass)))
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		_ = conn.Close()
		return nil, errProxyAuthRequired
	}
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, errBridgeUpstreamConnect
	}
	if !stop() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	stop = nil
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

// dialSOCKS5Proxy connects to target through a SOCKS5 proxy (RFC 1928 / RFC 1929).
func (b *ProxyBridge) dialSOCKS5Proxy(ctx context.Context, dialer *net.Dialer, timeout time.Duration, proxyURL *url.URL, target string) (net.Conn, error) {
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddress(proxyURL, "1080"))
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	if err := setHandshakeDeadline(ctx, conn, timeout); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := socks5Handshake(conn, proxyURL.User, target); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !stop() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	stop = nil
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func socks5Handshake(conn net.Conn, userInfo *url.Userinfo, target string) error {
	methods := []byte{5, 1, 0}
	if userInfo != nil {
		methods = []byte{5, 2, 0, 2}
	}
	if _, err := conn.Write(methods); err != nil {
		return err
	}
	var choice [2]byte
	if _, err := io.ReadFull(conn, choice[:]); err != nil {
		return err
	}
	if choice[0] != 5 {
		return errBridgeUpstreamConnect
	}
	switch choice[1] {
	case 0:
	case 2:
		if userInfo == nil {
			return errProxyAuthRequired
		}
		if err := socks5Auth(conn, userInfo); err != nil {
			return err
		}
	case 0xff:
		return errProxyAuthRequired
	default:
		return errProxyAuthRequired
	}
	req, err := socks5ConnectRequest(target)
	if err != nil {
		return err
	}
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return err
	}
	if head[0] != 5 || head[1] != 0 {
		return errBridgeUpstreamConnect
	}
	var addrLen int
	switch head[3] {
	case 1:
		addrLen = 4
	case 4:
		addrLen = 16
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(conn, n[:]); err != nil {
			return err
		}
		addrLen = int(n[0])
	default:
		return errBridgeUpstreamConnect
	}
	discard := make([]byte, addrLen+2)
	_, err = io.ReadFull(conn, discard)
	return err
}

func socks5Auth(conn net.Conn, userInfo *url.Userinfo) error {
	user := userInfo.Username()
	pass, _ := userInfo.Password()
	if len(user) > 255 || len(pass) > 255 {
		return errProxyAuthRequired
	}
	pkt := make([]byte, 0, 3+len(user)+len(pass))
	pkt = append(pkt, 1, byte(len(user)))
	pkt = append(pkt, user...)
	pkt = append(pkt, byte(len(pass)))
	pkt = append(pkt, pass...)
	if _, err := conn.Write(pkt); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply[0] != 1 || reply[1] != 0 {
		return errProxyAuthRequired
	}
	return nil
}

func socks5ConnectRequest(target string) ([]byte, error) {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid target port")
	}
	req := make([]byte, 0, 7+len(host))
	req = append(req, 5, 1, 0)
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap().WithZone("")
		if addr.Is4() {
			req = append(req, 1)
			req = append(req, addr.AsSlice()...)
		} else {
			req = append(req, 4)
			req = append(req, addr.AsSlice()...)
		}
	} else {
		if len(host) == 0 || len(host) > 255 {
			return nil, fmt.Errorf("invalid target host")
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	return req, nil
}

func (b *ProxyBridge) mapProxyErr(reqCtx context.Context, err error) error {
	if errors.Is(err, errProxyAuthRequired) || socksAuthenticationFailure(err) {
		return &Error{Kind: ErrAuthenticationFailed, Cause: err}
	}
	if b.netCtx.cfg.Mode == store.ProxyModeSystem {
		return err
	}
	var proxyErr *Error
	if errors.As(err, &proxyErr) {
		return err
	}
	if b.ctx.Err() != nil || reqCtx.Err() != nil || errors.Is(err, context.Canceled) {
		return err
	}
	return &Error{Kind: ErrConnectionFailed, Cause: err}
}

func (b *ProxyBridge) trackPair(a, c net.Conn) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.wg.Add(1)
	b.conns[a] = struct{}{}
	b.conns[c] = struct{}{}
	return true
}

func (b *ProxyBridge) untrackPair(a, c net.Conn) {
	b.mu.Lock()
	delete(b.conns, a)
	delete(b.conns, c)
	b.mu.Unlock()
}

func proxyAddress(u *url.URL, defaultPort string) string {
	if u.Port() != "" {
		return u.Host
	}
	return net.JoinHostPort(u.Hostname(), defaultPort)
}

func setHandshakeDeadline(ctx context.Context, conn net.Conn, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	return conn.SetDeadline(deadline)
}

func relayTunnel(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
}

type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

func (c *bufferedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
