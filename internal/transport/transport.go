// Package transport implements a protocol-agnostic WebSocket transport: it moves
// JSON text frames over a secured socket, performs the application heartbeat and
// reconnects with exponential backoff. It contains no gateway-specific logic.
package transport

import (
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"CM_JerryLn_Message/internal/logger"
)

// errNotConnected is returned when Send is called without an open socket.
var errNotConnected = errors.New("WebSocket 未连接")

// Options configures the transport.
type Options struct {
	URL                string
	Header             http.Header
	HeartbeatInterval  time.Duration
	HeartbeatTimeout   time.Duration
	HeartbeatFrame     string // JSON text frame sent on each tick
	AutoReconnect      bool
	ReconnectBaseDelay time.Duration
	ReconnectMaxDelay  time.Duration
	Logger             *logger.Logger
}

const (
	stateIdle = iota
	stateOpen
	stateClosed
)

// Transport moves frames over a single WebSocket connection.
type Transport struct {
	opts Options

	mu          sync.Mutex
	conn        *websocket.Conn
	state       int
	attempts    int
	manualClose bool
	writeMu     sync.Mutex

	hbMu    sync.Mutex
	hbStop  chan struct{}
	hbTimer *time.Timer

	reconnectTimer *time.Timer

	OnOpen             func()
	OnFrame            func(raw string)
	OnError            func(err error)
	OnClose            func()
	OnHeartbeatTimeout func()
	OnReconnecting     func(attempt int, delay time.Duration)
}

// New creates a Transport from the given options.
func New(opts Options) *Transport {
	return &Transport{opts: opts}
}

// IsOpen reports whether the connection is currently established.
func (t *Transport) IsOpen() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.conn != nil && t.state == stateOpen
}

// Connect performs the handshake and blocks until the socket is open or fails.
func (t *Transport) Connect() error {
	t.mu.Lock()
	t.manualClose = false
	t.mu.Unlock()

	header := t.opts.Header
	if header == nil {
		header = http.Header{}
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
		// TLS certificate verification is enabled by default.
	}
	conn, _, err := dialer.Dial(t.opts.URL, header)
	if err != nil {
		return err
	}

	t.mu.Lock()
	if t.manualClose {
		t.mu.Unlock()
		_ = conn.Close()
		return nil
	}
	t.conn = conn
	t.state = stateOpen
	t.attempts = 0
	t.mu.Unlock()

	t.opts.Logger.Debug("transport open", t.opts.URL)
	if t.OnOpen != nil {
		t.OnOpen()
	}
	go t.readLoop(conn)
	t.startHeartbeat()
	return nil
}

func (t *Transport) readLoop(conn *websocket.Conn) {
	defer t.cleanup()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.opts.Logger.Debug("read error", err.Error())
			t.handleDisconnect()
			return
		}
		t.opts.Logger.Debug("frame received")
		if t.OnFrame != nil {
			t.OnFrame(string(data))
		}
	}
}

func (t *Transport) handleDisconnect() {
	t.mu.Lock()
	if t.state == stateClosed {
		t.mu.Unlock()
		return
	}
	t.state = stateClosed
	t.conn = nil
	manual := t.manualClose
	t.mu.Unlock()

	t.stopHeartbeat()
	if t.OnClose != nil {
		t.OnClose()
	}
	if !manual && t.opts.AutoReconnect {
		t.scheduleReconnect()
	}
}

func (t *Transport) cleanup() {
	t.stopHeartbeat()
}

// Send writes a payload as a text frame. Strings are sent verbatim; everything
// else is JSON-encoded.
func (t *Transport) Send(payload interface{}) error {
	var text []byte
	switch p := payload.(type) {
	case string:
		text = []byte(p)
	default:
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		text = b
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.mu.Lock()
	conn := t.conn
	open := t.state == stateOpen
	t.mu.Unlock()
	if conn == nil || !open {
		return errNotConnected
	}
	return conn.WriteMessage(websocket.TextMessage, text)
}

// NotifyAlive cancels any pending heartbeat timeout; call it on every inbound frame.
func (t *Transport) NotifyAlive() {
	t.hbMu.Lock()
	defer t.hbMu.Unlock()
	if t.hbTimer != nil {
		t.hbTimer.Stop()
		t.hbTimer = nil
	}
}

func (t *Transport) startHeartbeat() {
	t.stopHeartbeat()
	t.hbStop = make(chan struct{})
	go func() {
		ticker := time.NewTicker(t.opts.HeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-t.hbStop:
				return
			case <-ticker.C:
				if !t.IsOpen() {
					continue
				}
				if err := t.Send(t.opts.HeartbeatFrame); err != nil {
					return
				}
				t.opts.Logger.Debug("heartbeat sent")
				t.armHeartbeatTimeout()
			}
		}
	}()
}

func (t *Transport) armHeartbeatTimeout() {
	t.hbMu.Lock()
	if t.hbTimer != nil {
		t.hbTimer.Stop()
	}
	t.hbTimer = time.AfterFunc(t.opts.HeartbeatTimeout, func() {
		t.opts.Logger.Error("heartbeat timeout")
		if t.OnHeartbeatTimeout != nil {
			t.OnHeartbeatTimeout()
		}
		t.mu.Lock()
		conn := t.conn
		t.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
	})
	t.hbMu.Unlock()
}

func (t *Transport) stopHeartbeat() {
	t.hbMu.Lock()
	if t.hbTimer != nil {
		t.hbTimer.Stop()
		t.hbTimer = nil
	}
	stop := t.hbStop
	t.hbStop = nil
	t.hbMu.Unlock()
	if stop != nil {
		close(stop)
	}
}

func (t *Transport) scheduleReconnect() {
	t.mu.Lock()
	t.attempts++
	attempt := t.attempts
	base := t.opts.ReconnectBaseDelay
	if base <= 0 {
		base = 3 * time.Second
	}
	maxDelay := t.opts.ReconnectMaxDelay
	if maxDelay <= 0 {
		maxDelay = 60 * time.Second
	}
	delay := base
	for i := 1; i < attempt; i++ {
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	jitter := time.Duration(float64(delay) * 0.2 * (rand.Float64() - 0.5))
	delay += jitter
	if delay < 0 {
		delay = 0
	}
	t.mu.Unlock()

	if t.OnReconnecting != nil {
		t.OnReconnecting(attempt, delay)
	}
	t.reconnectTimer = time.AfterFunc(delay, func() {
		t.reconnectTimer = nil
		t.mu.Lock()
		manual := t.manualClose
		t.mu.Unlock()
		if manual {
			return
		}
		if err := t.Connect(); err != nil {
			t.opts.Logger.Error("reconnect failed", err.Error())
			t.scheduleReconnect()
		}
	})
}

// Close terminates the connection and cancels any reconnection. It is safe to
// call multiple times.
func (t *Transport) Close() {
	t.mu.Lock()
	t.manualClose = true
	if t.reconnectTimer != nil {
		t.reconnectTimer.Stop()
		t.reconnectTimer = nil
	}
	conn := t.conn
	t.conn = nil
	t.state = stateClosed
	t.mu.Unlock()
	t.stopHeartbeat()
	if conn != nil {
		_ = conn.Close()
	}
}
