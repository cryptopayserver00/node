package electrum

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"
)

// Session keeps one Electrum connection open for multiple RPCs (block sweeps).
type Session struct {
	ep     Endpoint
	conn   net.Conn
	reader *bufio.Reader
	nextID int
	mu     sync.Mutex
}

// Dial opens a TLS/TCP session to the endpoint.
func Dial(ctx context.Context, ep Endpoint) (*Session, error) {
	if ep.Host == "" || ep.Port == 0 {
		return nil, fmt.Errorf("invalid electrum endpoint")
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	addr := fmt.Sprintf("%s:%d", ep.Host, ep.Port)

	var conn net.Conn
	var err error
	if ep.TLS {
		tlsCfg := &tls.Config{ServerName: ep.Host, MinVersion: tls.VersionTLS12}
		conn, err = tls.DialWithDialer(&dialer, "tcp", addr, tlsCfg)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("electrum dial %s: %w", addr, err)
	}

	s := &Session{ep: ep, conn: conn, reader: bufio.NewReader(conn), nextID: 1}
	return s, nil
}

// DialFirst tries endpoints until one connects.
func DialFirst(ctx context.Context, endpoints []Endpoint) (*Session, error) {
	var last error
	for _, ep := range endpoints {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s, err := Dial(ctx, ep)
		if err != nil {
			last = err
			continue
		}
		return s, nil
	}
	if last != nil {
		return nil, last
	}
	return nil, fmt.Errorf("no electrum endpoints")
}

func (s *Session) Close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

// Call sends one JSON-RPC request on the open connection.
func (s *Session) Call(ctx context.Context, method string, params []any, dest any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	deadline := time.Now().Add(25 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = s.conn.SetDeadline(deadline)

	id := s.nextID
	s.nextID++
	payload, err := json.Marshal(rpcRequest{ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	if _, err := s.conn.Write(append(payload, '\n')); err != nil {
		return fmt.Errorf("electrum write %s: %w", method, err)
	}

	line, err := s.reader.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("electrum read %s: %w", method, err)
	}

	var resp rpcResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("electrum decode %s: %w", method, err)
	}
	if resp.Error != nil {
		return fmt.Errorf("electrum %s: %s", method, resp.Error.Message)
	}
	if dest == nil {
		return nil
	}
	if len(resp.Result) == 0 || string(resp.Result) == "null" {
		return fmt.Errorf("electrum %s: empty result", method)
	}
	return json.Unmarshal(resp.Result, dest)
}
