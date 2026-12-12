// Package lsp implements `gx lsp`, a zero-dependency (Go standard library only)
// Language Server Protocol 3.17 server for .gx single-file UI components.
//
// It provides fault-tolerant diagnostics (syntax, Catalog/ComponentSig contract,
// go/types and compiler/vet GX1001–GX1008), context-aware completion, hover,
// navigation, formatting, color swatches, semantic tokens, code lenses, inlay
// hints, and an optional `gopls` sidecar proxy for embedded Go expressions that
// operates on virtual in-memory *_gx.go overlays.
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// JSON-RPC 2.0 / LSP error codes.
const (
	codeParseError           = -32700
	codeInvalidRequest       = -32600
	codeMethodNotFound       = -32601
	codeInvalidParams        = -32602
	codeInternalError        = -32603
	codeServerNotInitialized = -32002
	codeRequestCancelled     = -32800
)

// rpcError is a JSON-RPC 2.0 error object.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("jsonrpc %d: %s", e.Code, e.Message) }

// message is a JSON-RPC 2.0 request, notification, or response envelope.
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (m *message) isRequest() bool      { return m.Method != "" && len(m.ID) > 0 }
func (m *message) isNotification() bool { return m.Method != "" && len(m.ID) == 0 }
func (m *message) isResponse() bool     { return m.Method == "" && len(m.ID) > 0 }

// conn is a bidirectional `Content-Length` framed JSON-RPC 2.0 stream usable both
// as the LSP server endpoint (editor <-> gx lsp) and as a client (gx lsp <-> gopls).
type conn struct {
	r       *bufio.Reader
	w       io.Writer
	wmu     sync.Mutex
	nextID  atomic.Int64
	pmu     sync.Mutex
	pending map[string]chan *message
	closed  chan struct{}
	once    sync.Once
}

func newConn(r io.Reader, w io.Writer) *conn {
	return &conn{
		r:       bufio.NewReaderSize(r, 64*1024),
		w:       w,
		pending: make(map[string]chan *message),
		closed:  make(chan struct{}),
	}
}

// readMessage reads exactly one framed message (headers + JSON body).
func (c *conn) readMessage() (*message, error) {
	tp := textproto.NewReader(c.r)
	hdr, err := tp.ReadMIMEHeader()
	if err != nil {
		if errors.Is(err, io.EOF) || strings.Contains(err.Error(), "EOF") {
			return nil, io.EOF
		}
		return nil, err
	}
	lenStr := hdr.Get("Content-Length")
	if lenStr == "" {
		return nil, fmt.Errorf("jsonrpc: missing Content-Length header")
	}
	n, err := strconv.Atoi(strings.TrimSpace(lenStr))
	if err != nil || n < 0 {
		return nil, fmt.Errorf("jsonrpc: invalid Content-Length %q", lenStr)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return nil, err
	}
	var m message
	if err := json.Unmarshal(body, &m); err != nil {
		return &message{Error: &rpcError{Code: codeParseError, Message: err.Error()}}, nil
	}
	return &m, nil
}

// writeMessage frames and writes one message atomically.
func (c *conn) writeMessage(m *message) error {
	m.JSONRPC = "2.0"
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = c.w.Write(body)
	return err
}

func marshalRaw(v any) json.RawMessage {
	if v == nil {
		return json.RawMessage("null")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// reply sends a successful response (a nil result is encoded as JSON null).
func (c *conn) reply(id json.RawMessage, result any) error {
	return c.writeMessage(&message{ID: id, Result: marshalRaw(result)})
}

// replyError sends an error response.
func (c *conn) replyError(id json.RawMessage, code int, msg string) error {
	return c.writeMessage(&message{ID: id, Error: &rpcError{Code: code, Message: msg}})
}

// notify sends a notification.
func (c *conn) notify(method string, params any) error {
	return c.writeMessage(&message{Method: method, Params: marshalRaw(params)})
}

// call sends a request and blocks until its response arrives, ctx is done, or the
// connection closes. Responses are delivered by dispatchResponse from the read loop.
func (c *conn) call(ctx context.Context, method string, params any, result any) error {
	id := c.nextID.Add(1)
	idRaw := json.RawMessage(strconv.FormatInt(id, 10))
	ch := make(chan *message, 1)
	c.pmu.Lock()
	c.pending[string(idRaw)] = ch
	c.pmu.Unlock()
	defer func() {
		c.pmu.Lock()
		delete(c.pending, string(idRaw))
		c.pmu.Unlock()
	}()
	if err := c.writeMessage(&message{ID: idRaw, Method: method, Params: marshalRaw(params)}); err != nil {
		return err
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if result != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, result)
		}
		return nil
	case <-ctx.Done():
		_ = c.notify("$/cancelRequest", map[string]any{"id": id})
		return ctx.Err()
	case <-c.closed:
		return io.ErrClosedPipe
	}
}

// dispatchResponse routes a response to its waiting call; reports whether it matched.
func (c *conn) dispatchResponse(m *message) bool {
	key := strings.TrimSpace(string(m.ID))
	c.pmu.Lock()
	ch, ok := c.pending[key]
	c.pmu.Unlock()
	if ok {
		ch <- m
	}
	return ok
}

func (c *conn) close() {
	c.once.Do(func() { close(c.closed) })
}
