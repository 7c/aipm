package cli

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// With TLS on, the port also answers plain HTTP, but only to this machine: agents on the
// server's own machine keep their default http://127.0.0.1 address and need nothing set up,
// and nothing in clear text leaves the machine. Connections are told apart by their first
// byte: a TLS handshake starts with 0x16, an HTTP request with a letter.

const (
	tlsHandshakeByte = 0x16
	sniffTimeout     = 10 * time.Second
	maxAcceptBackoff = time.Second
)

// isLoopbackAddr reports whether a connection comes from this machine.
func isLoopbackAddr(a net.Addr) bool {
	tcp, ok := a.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

// serveMixed serves hs on ln: TLS to everyone, plain HTTP only to connections isLocal accepts.
// Plain HTTP from anywhere else goes to the TLS side, which answers it with 400 as before.
// Closing hs closes ln. The channel carries the errors that end serving.
func serveMixed(hs *http.Server, ln net.Listener, cfg *tls.Config, isLocal func(net.Addr) bool) <-chan error {
	closeAll := sync.OnceFunc(func() { ln.Close() })
	done := make(chan struct{})
	stop := sync.OnceFunc(func() { close(done); closeAll() })
	tlsSide, plainSide := &connQueue{addr: ln.Addr(), done: done, stop: stop}, &connQueue{addr: ln.Addr(), done: done, stop: stop}
	tlsSide.conns, plainSide.conns = make(chan net.Conn), make(chan net.Conn)
	errc := make(chan error, 3)
	go func() { errc <- hs.Serve(tls.NewListener(tlsSide, cfg)) }()
	go func() { errc <- hs.Serve(plainSide) }()
	go func() {
		backoff := 5 * time.Millisecond
		for {
			c, err := ln.Accept()
			if errors.Is(err, net.ErrClosed) {
				stop()
				return
			}
			if err != nil { // a passing failure such as too many open files: wait and go on
				time.Sleep(backoff)
				backoff = min(2*backoff, maxAcceptBackoff)
				continue
			}
			backoff = 5 * time.Millisecond
			go dispatch(c, tlsSide, plainSide, isLocal) // reading the first byte must not hold up the next client
		}
	}()
	return errc
}

// dispatch hands a connection to the TLS side or, from this machine and not a handshake, to
// the plain side.
func dispatch(c net.Conn, tlsSide, plainSide *connQueue, isLocal func(net.Addr) bool) {
	if !isLocal(c.RemoteAddr()) {
		tlsSide.push(c)
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(sniffTimeout))
	first := make([]byte, 1)
	n, err := c.Read(first)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil || n == 0 {
		c.Close()
		return
	}
	peeked := &peekedConn{Conn: c, first: first}
	if first[0] == tlsHandshakeByte {
		tlsSide.push(peeked)
	} else {
		plainSide.push(peeked)
	}
}

// connQueue is a listener that dispatch feeds by hand.
type connQueue struct {
	addr  net.Addr
	conns chan net.Conn
	done  chan struct{}
	stop  func()
}

func (q *connQueue) Accept() (net.Conn, error) {
	select {
	case c := <-q.conns:
		return c, nil
	case <-q.done:
		return nil, net.ErrClosed
	}
}

func (q *connQueue) Close() error   { q.stop(); return nil }
func (q *connQueue) Addr() net.Addr { return q.addr }

func (q *connQueue) push(c net.Conn) {
	select {
	case q.conns <- c:
	case <-q.done:
		c.Close()
	}
}

// peekedConn gives back the byte dispatch read to tell TLS from plain HTTP.
type peekedConn struct {
	net.Conn
	first []byte
}

func (c *peekedConn) Read(p []byte) (int, error) {
	if len(c.first) > 0 {
		n := copy(p, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

// loopbackTwin is the loopback address the server also listens on when --addr names one
// specific address other machines use: agents on this machine call 127.0.0.1 by default.
// Empty when the address already covers loopback (all addresses, or loopback itself).
func loopbackTwin(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) || isLoopbackHost(host) {
		return ""
	}
	return net.JoinHostPort("127.0.0.1", port)
}

// listenAll opens the address the server was given and, when that is one specific address of
// this machine other machines use, its loopback twin too. Not getting the twin is a warning
// (returned as text), not a failure.
func listenAll(addr string) (listeners []net.Listener, warning string, err error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("cannot listen on %s: %w", addr, err)
	}
	twin := loopbackTwin(addr)
	if twin == "" {
		return []net.Listener{ln}, "", nil
	}
	local, err := net.Listen("tcp", twin)
	if err != nil {
		return []net.Listener{ln}, fmt.Sprintf("agents on this machine call %s, but it cannot be opened: %v", twin, err), nil
	}
	return []net.Listener{ln, local}, "", nil
}

func listenerAddrs(lns []net.Listener) []string {
	out := make([]string, 0, len(lns))
	for _, ln := range lns {
		out = append(out, ln.Addr().String())
	}
	return out
}
