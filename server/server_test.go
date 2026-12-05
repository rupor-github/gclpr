package server

import (
	"bufio"
	"bytes"
	"crypto/mldsa"
	"crypto/sha256"
	"fmt"
	"net"
	"net/rpc"
	"strings"
	"sync"
	"testing"

	"github.com/rupor-github/gclpr/util"
)

// Echo is a test RPC service that echoes data back.
type Echo struct{}

func (e *Echo) Send(text string, _ *struct{}) error {
	return nil
}

func (e *Echo) Reverse(text string, resp *string) error {
	runes := []rune(text)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	*resp = string(runes)
	return nil
}

func (e *Echo) Repeat(text string, resp *string) error {
	*resp = text + text
	return nil
}

// clientSecConn mirrors the client-side secConn from cmd/cli/main_cli.go.
// We duplicate it here to avoid importing main packages.
type clientSecConn struct {
	conn    net.Conn
	br      *bufio.Reader
	payload bytes.Reader
	keyID   [sha256.Size]byte
	key     *mldsa.PrivateKey
}

func (sc *clientSecConn) Read(p []byte) (n int, err error) {
	if sc.payload.Len() == 0 {
		data, err := util.ReadFrame(sc.br)
		if err != nil {
			return 0, err
		}
		sc.payload.Reset(data)
	}
	return sc.payload.Read(p)
}

func (sc *clientSecConn) Write(p []byte) (n int, err error) {
	out, err := util.SignRPCFrame(p, sc.keyID, sc.key)
	if err != nil {
		return 0, err
	}
	if err = util.WriteFrame(sc.conn, out); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (sc *clientSecConn) Close() error {
	return sc.conn.Close()
}

// startTestServer starts a TCP server with the given trusted keys
// and returns the listener address. The server handles connections
// in background goroutines. Call the returned cleanup function when done.
func startTestServer(t *testing.T, pkeys util.TrustedKeys) (string, func()) {
	t.Helper()

	srv := rpc.NewServer()
	if err := srv.Register(&Echo{}); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				sc := &secConn{
					conn:      conn,
					br:        bufio.NewReader(conn),
					pkeys:     pkeys,
					locked:    nil,
					ioTimeout: 0, // no timeout in tests
				}
				defer sc.Close()
				srv.ServeConn(sc)
			})
		}
	}()

	cleanup := func() {
		ln.Close()
		wg.Wait()
	}

	return ln.Addr().String(), cleanup
}

// generateTestKeys creates an ML-DSA-87 identity and enrolls it in the test server's trusted set.
func generateTestKeys(t *testing.T) (*mldsa.PrivateKey, util.TrustedKeys) {
	t.Helper()

	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}

	pk := key.PublicKey()
	return key, util.TrustedKeys{sha256.Sum256(pk.Bytes()): pk}
}

func dialClient(t *testing.T, addr string, key *mldsa.PrivateKey) *rpc.Client {
	t.Helper()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}

	sc := &clientSecConn{
		conn:  conn,
		br:    bufio.NewReader(conn),
		keyID: sha256.Sum256(key.PublicKey().Bytes()),
		key:   key,
	}
	return rpc.NewClient(sc)
}

func TestRPCRoundTrip(t *testing.T) {
	key, pkeys := generateTestKeys(t)
	addr, cleanup := startTestServer(t, pkeys)
	defer cleanup()

	client := dialClient(t, addr, key)
	defer client.Close()

	t.Run("send_no_response", func(t *testing.T) {
		err := client.Call("Echo.Send", "hello", &struct{}{})
		if err != nil {
			t.Fatalf("Echo.Send: %v", err)
		}
	})

	t.Run("reverse", func(t *testing.T) {
		var resp string
		err := client.Call("Echo.Reverse", "hello world", &resp)
		if err != nil {
			t.Fatalf("Echo.Reverse: %v", err)
		}
		if resp != "dlrow olleh" {
			t.Fatalf("got %q, want %q", resp, "dlrow olleh")
		}
	})

	t.Run("repeat", func(t *testing.T) {
		var resp string
		err := client.Call("Echo.Repeat", "abc", &resp)
		if err != nil {
			t.Fatalf("Echo.Repeat: %v", err)
		}
		if resp != "abcabc" {
			t.Fatalf("got %q, want %q", resp, "abcabc")
		}
	})
}

func TestRPCLargePayload(t *testing.T) {
	key, pkeys := generateTestKeys(t)
	addr, cleanup := startTestServer(t, pkeys)
	defer cleanup()

	client := dialClient(t, addr, key)
	defer client.Close()

	// 512 KiB string -- well beyond a single TCP segment
	large := strings.Repeat("A", 512*1024)
	var resp string
	err := client.Call("Echo.Repeat", large, &resp)
	if err != nil {
		t.Fatalf("Echo.Repeat with large payload: %v", err)
	}
	if len(resp) != len(large)*2 {
		t.Fatalf("response length = %d, want %d", len(resp), len(large)*2)
	}
}

func TestRPCMultipleCalls(t *testing.T) {
	key, pkeys := generateTestKeys(t)
	addr, cleanup := startTestServer(t, pkeys)
	defer cleanup()

	client := dialClient(t, addr, key)
	defer client.Close()

	// Multiple sequential calls on the same connection
	for i := range 50 {
		input := fmt.Sprintf("message-%d", i)
		var resp string
		err := client.Call("Echo.Reverse", input, &resp)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		// Verify by reversing the response
		runes := []rune(resp)
		for a, b := 0, len(runes)-1; a < b; a, b = a+1, b-1 {
			runes[a], runes[b] = runes[b], runes[a]
		}
		if string(runes) != input {
			t.Fatalf("call %d: double-reverse got %q, want %q", i, string(runes), input)
		}
	}
}

func TestRPCMultipleClients(t *testing.T) {
	key, pkeys := generateTestKeys(t)
	addr, cleanup := startTestServer(t, pkeys)
	defer cleanup()

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			client := dialClient(t, addr, key)
			defer client.Close()

			var resp string
			input := fmt.Sprintf("client-%d", i)
			err := client.Call("Echo.Reverse", input, &resp)
			if err != nil {
				t.Errorf("client %d: %v", i, err)
				return
			}
			runes := []rune(resp)
			for a, b := 0, len(runes)-1; a < b; a, b = a+1, b-1 {
				runes[a], runes[b] = runes[b], runes[a]
			}
			if string(runes) != input {
				t.Errorf("client %d: got %q, want %q", i, string(runes), input)
			}
		})
	}
	wg.Wait()
}

func TestRPCUntrustedKey(t *testing.T) {
	_, pkeys := generateTestKeys(t)
	addr, cleanup := startTestServer(t, pkeys)
	defer cleanup()

	// Generate a different key pair -- not in server's trusted set
	untrusted, _ := generateTestKeys(t)

	client := dialClient(t, addr, untrusted)
	defer client.Close()

	err := client.Call("Echo.Send", "hello", &struct{}{})
	if err == nil {
		t.Fatal("expected error with untrusted key, got nil")
	}
}

func TestRPCBadMagic(t *testing.T) {
	key, pkeys := generateTestKeys(t)
	addr, cleanup := startTestServer(t, pkeys)
	defer cleanup()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	out, err := util.SignRPCFrame([]byte("test payload"), sha256.Sum256(key.PublicKey().Bytes()), key)
	if err != nil {
		t.Fatal(err)
	}
	// A v2 marker must be rejected.
	copy(out, "gclpr\x02")
	if err := util.WriteFrame(conn, out); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}

	// Server should reject -- client read should get an error.
	// The server closes the connection on bad magic,
	// so we may get EOF or a connection reset.
	// Try reading again if the first read succeeds -- at least one read should fail.
	buf := make([]byte, 1024)
	_, err = conn.Read(buf)
	if err == nil {
		_, err = conn.Read(buf)
	}
	if err == nil {
		t.Error("expected error reading from rejected connection, got nil")
	}
}
