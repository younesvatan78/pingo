// Package api is the local protocol between the Pingo window and the Pingo service:
// newline-delimited JSON over a named pipe (a Unix socket elsewhere, for tests).
//
// Request:  {"id":1,"method":"connect","params":{...}}
// Response: {"id":1,"result":{...}} or {"id":1,"error":"..."}
// The "watch" method turns the connection into a stream of {"event":"state","data":{...}}
// lines, pushed on every change and once a second while connected.
package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
)

// PipeName is the Windows named pipe the service listens on.
const PipeName = `\\.\pipe\pingo`

type Request struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Event  string          `json:"event,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
}

// HandlerFunc answers one method call.
type HandlerFunc func(ctx context.Context, params json.RawMessage) (any, error)

// Server dispatches requests to handlers and fans out watch events.
type Server struct {
	handlers map[string]HandlerFunc

	mu       sync.Mutex
	watchers map[chan []byte]struct{}
}

func NewServer() *Server {
	return &Server{handlers: map[string]HandlerFunc{}, watchers: map[chan []byte]struct{}{}}
}

func (s *Server) Handle(method string, h HandlerFunc) { s.handlers[method] = h }

// Publish sends an event to every watcher. Slow watchers drop events rather than block
// the service (the next event carries the full state anyway).
func (s *Server) Publish(event string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	line, _ := json.Marshal(Response{Event: event, Data: raw})
	line = append(line, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.watchers {
		select {
		case ch <- line:
		default:
		}
	}
}

// Watchers reports how many windows are listening (the service skips stats work when 0).
func (s *Server) Watchers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.watchers)
}

// Serve accepts connections until ln is closed.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.serveConn(ctx, c)
	}
}

const maxLine = 4 << 20 // pasted subscriptions can be large

func (s *Server) serveConn(ctx context.Context, c net.Conn) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	var wmu sync.Mutex
	write := func(r Response) {
		line, _ := json.Marshal(r)
		wmu.Lock()
		c.Write(append(line, '\n'))
		wmu.Unlock()
	}
	for sc.Scan() {
		var req Request
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			write(Response{Error: "bad request"})
			continue
		}
		if req.Method == "watch" {
			s.watch(ctx, c, req.ID)
			return
		}
		h := s.handlers[req.Method]
		if h == nil {
			write(Response{ID: req.ID, Error: "unknown method " + req.Method})
			continue
		}
		// Calls run concurrently so a slow one (connect, latency test) does not block
		// status queries on the same connection.
		go func(req Request) {
			res, err := h(ctx, req.Params)
			if err != nil {
				write(Response{ID: req.ID, Error: err.Error()})
				return
			}
			raw, err := json.Marshal(res)
			if err != nil {
				write(Response{ID: req.ID, Error: err.Error()})
				return
			}
			write(Response{ID: req.ID, Result: raw})
		}(req)
	}
}

func (s *Server) watch(ctx context.Context, c net.Conn, id int64) {
	ch := make(chan []byte, 16)
	s.mu.Lock()
	s.watchers[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.watchers, ch)
		s.mu.Unlock()
	}()
	ack, _ := json.Marshal(Response{ID: id, Result: json.RawMessage(`true`)})
	if _, err := c.Write(append(ack, '\n')); err != nil {
		return
	}
	// Detect the client going away even when no events are flowing.
	gone := make(chan struct{})
	go func() {
		buf := make([]byte, 1)
		for {
			if _, err := c.Read(buf); err != nil {
				close(gone)
				return
			}
		}
	}()
	if h := s.handlers["state"]; h != nil { // initial full state
		if res, err := h(ctx, nil); err == nil {
			raw, _ := json.Marshal(res)
			line, _ := json.Marshal(Response{Event: "state", Data: raw})
			c.Write(append(line, '\n'))
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-gone:
			return
		case line := <-ch:
			if _, err := c.Write(line); err != nil {
				return
			}
		}
	}
}

// Client calls the service. Safe for concurrent use.
type Client struct {
	c      net.Conn
	nextID atomic.Int64
	mu     sync.Mutex
	wait   map[int64]chan Response
	done   chan struct{}
	err    error
}

// NewClient wraps a connection from Dial.
func NewClient(c net.Conn) *Client {
	cl := &Client{c: c, wait: map[int64]chan Response{}, done: make(chan struct{})}
	go cl.readLoop()
	return cl
}

func (cl *Client) readLoop() {
	sc := bufio.NewScanner(cl.c)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var r Response
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			continue
		}
		cl.mu.Lock()
		ch := cl.wait[r.ID]
		delete(cl.wait, r.ID)
		cl.mu.Unlock()
		if ch != nil {
			ch <- r
		}
	}
	cl.mu.Lock()
	cl.err = errors.New("service connection closed")
	for id, ch := range cl.wait {
		ch <- Response{ID: id, Error: cl.err.Error()}
		delete(cl.wait, id)
	}
	cl.mu.Unlock()
	close(cl.done)
}

// Call invokes method and decodes the result into out (may be nil).
func (cl *Client) Call(ctx context.Context, method string, params, out any) error {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	id := cl.nextID.Add(1)
	ch := make(chan Response, 1)
	cl.mu.Lock()
	if cl.err != nil {
		cl.mu.Unlock()
		return cl.err
	}
	cl.wait[id] = ch
	cl.mu.Unlock()
	line, _ := json.Marshal(Request{ID: id, Method: method, Params: raw})
	if _, err := cl.c.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("service: %w", err)
	}
	select {
	case <-ctx.Done():
		cl.mu.Lock()
		delete(cl.wait, id)
		cl.mu.Unlock()
		return ctx.Err()
	case r := <-ch:
		if r.Error != "" {
			return errors.New(r.Error)
		}
		if out != nil && len(r.Result) > 0 {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	}
}

func (cl *Client) Close() error { return cl.c.Close() }

// Done is closed when the connection drops.
func (cl *Client) Done() <-chan struct{} { return cl.done }

// Watch streams events from a dedicated connection until ctx ends or it drops.
func Watch(ctx context.Context, c net.Conn, onEvent func(event string, data json.RawMessage)) error {
	defer c.Close()
	go func() { <-ctx.Done(); c.Close() }()
	line, _ := json.Marshal(Request{ID: 1, Method: "watch"})
	if _, err := c.Write(append(line, '\n')); err != nil {
		return err
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var r Response
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Event != "" {
			onEvent(r.Event, r.Data)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("service connection closed")
}
