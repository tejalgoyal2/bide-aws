package feed

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// tunnel forwards TCP to a server, and can go silent on the connections it
// already has while new ones still work: what a network path that drops a
// long-lived connection looks like from the client.
type tunnel struct {
	net.Listener
	to     string
	mu     sync.Mutex
	silent []chan struct{}
}

func newTunnel(t *testing.T, to string) *tunnel {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tn := &tunnel{Listener: l, to: to}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", to)
			if err != nil {
				c.Close()
				continue
			}
			mute := make(chan struct{})
			tn.mu.Lock()
			tn.silent = append(tn.silent, mute)
			tn.mu.Unlock()
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						dst.Close()
						return
					}
					select {
					case <-mute: // swallow it: no data, no reset, no close
					default:
						_, _ = dst.Write(buf[:n])
					}
				}
			}
			go pipe(up, c)
			go pipe(c, up)
		}
	}()
	return tn
}

func (tn *tunnel) goSilent() {
	tn.mu.Lock()
	defer tn.mu.Unlock()
	for _, m := range tn.silent {
		close(m)
	}
	tn.silent = nil
}

// On 2 January 2027 one warm container failed every poll for 14 minutes while
// fresh containers read the same feed: it kept reusing an HTTP/2 connection
// that had gone dead. A dead connection may cost one poll, never the next.
func TestDeadConnectionCostsOnePoll(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Proto)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	tn := newTunnel(t, srv.Listener.Addr().String())
	url := "https://" + tn.Addr().String()

	c := NewClient(500 * time.Millisecond)
	// Only trust the test server; what the client offers it must stay its own.
	c.HTTP.Transport.(*http.Transport).TLSClientConfig.RootCAs = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs

	get := func() (string, error) {
		b, err := c.Get(context.Background(), url)
		return string(b), err
	}
	if b, err := get(); err != nil || b != "HTTP/1.1" {
		t.Fatalf("first poll: %q, %v", b, err)
	}
	tn.goSilent()
	if _, err := get(); err == nil {
		t.Fatal("the connection was meant to be dead")
	}
	for i := 0; i < 3; i++ {
		if _, err := get(); err != nil {
			t.Fatalf("poll %d after the dead connection still fails: %v", i+1, err)
		}
	}
}
