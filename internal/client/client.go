// Package client implements a standalone gateway messaging client: connection,
// authentication, text/rich-media sending, file upload and inbound dispatch.
//
// The protocol is intentionally minimal: a secured WebSocket carrying JSON text
// frames. There is no send acknowledgement from the gateway; a successful SendText
// only means the frame was written to the socket.
package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"CM_JerryLn_Message/internal/event"
	"CM_JerryLn_Message/internal/logger"
	"CM_JerryLn_Message/internal/message"
	"CM_JerryLn_Message/internal/model"
	"CM_JerryLn_Message/internal/transport"
)

// Gateway defaults. The endpoint host/path is fixed by the carrier; it is the
// only address this client will ever contact.
const (
	DefaultWSSURL    = "wss://5gvas01.cmicmaap.com/gtw-ai/openclaw/ws/msg"
	DefaultUploadURL = "https://5gvas01.cmicmaap.com/gtw-ai/openclaw/api"
	DefaultVersion   = "2.0"
)

var apiKeyPrefix = regexp.MustCompile(`^(ak_|app_)`)

// Options configures a Client.
type Options struct {
	APIKey             string
	ServerURL          string
	UploadURL          string
	Version            string
	HeartbeatInterval  time.Duration
	HeartbeatTimeout   time.Duration
	AuthTimeout        time.Duration
	AckWait            time.Duration
	AutoReconnect      bool
	ReconnectBaseDelay time.Duration
	ReconnectMaxDelay  time.Duration
	LogLevel           string
}

// Client is a standalone gateway messaging client.
type Client struct {
	apiKey        string
	serverURL     string
	uploadURL     string
	version       string
	heartbeatInt  time.Duration
	heartbeatTO   time.Duration
	authTimeout   time.Duration
	ackWait       time.Duration
	autoReconnect bool
	logger        *logger.Logger

	transport *transport.Transport

	mu           sync.Mutex
	state        model.ConnectionState
	lastFrom     string
	authWaiters  []chan authResult
	readyWaiters []chan error

	pendingSend sync.Map // messageID -> *sendBucket

	events *event.Emitter
}

type authResult struct {
	ok  bool
	msg string
}

type sendBucket struct {
	mu    sync.Mutex
	items []string
}

// New constructs a Client. AutoReconnect defaults to true.
func New(opts Options) (*Client, error) {
	if opts.APIKey == "" {
		return nil, errors.New("缺少 apiKey")
	}
	if !apiKeyPrefix.MatchString(opts.APIKey) {
		return nil, errors.New("API Key 必须以 ak_ 或 app_ 开头")
	}
	c := &Client{
		apiKey:        opts.APIKey,
		serverURL:     orDefault(opts.ServerURL, DefaultWSSURL),
		uploadURL:     orDefault(opts.UploadURL, DefaultUploadURL),
		version:       orDefault(opts.Version, DefaultVersion),
		heartbeatInt:  orDuration(opts.HeartbeatInterval, 15*time.Second),
		heartbeatTO:   orDuration(opts.HeartbeatTimeout, 10*time.Second),
		authTimeout:   orDuration(opts.AuthTimeout, 10*time.Second),
		ackWait:       orDuration(opts.AckWait, 1500*time.Millisecond),
		autoReconnect: opts.AutoReconnect,
		logger:        logger.New(opts.LogLevel),
		events:        event.NewEmitter(),
	}
	if !c.autoReconnect {
		// AutoReconnect defaults to true when unset.
		c.autoReconnect = true
	}
	c.setupTransport()
	return c, nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func orDuration(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

func (c *Client) setupTransport() {
	tr := transport.New(transport.Options{
		URL:                c.serverURL,
		Header:             http.Header{"X-API-Key": []string{c.apiKey}},
		HeartbeatInterval:  c.heartbeatInt,
		HeartbeatTimeout:   c.heartbeatTO,
		HeartbeatFrame:     `{"type":"ping"}`,
		AutoReconnect:      c.autoReconnect,
		ReconnectBaseDelay: 3 * time.Second,
		ReconnectMaxDelay:  60 * time.Second,
		Logger:             c.logger,
	})
	tr.OnOpen = c.handleOpen
	tr.OnFrame = c.handleFrame
	tr.OnError = func(err error) { c.events.Emit("error", err) }
	tr.OnClose = c.handleClose
	tr.OnHeartbeatTimeout = func() { c.events.Emit("heartbeat_timeout") }
	tr.OnReconnecting = func(attempt int, delay time.Duration) {
		c.setState(model.StateReconnecting)
		c.events.Emit("reconnecting", attempt, delay)
	}
	c.transport = tr
}

// SetLogLevel changes the active log level at runtime.
func (c *Client) SetLogLevel(level string) {
	c.logger.SetLevel(level)
}

// On registers a handler for a named event. Event names include: connected,
// disconnected, message, error, state, reconnecting, heartbeat,
// heartbeat_timeout, server_error, server_rejection, unknown_frame,
// media_processed.
func (c *Client) On(name string, fn func(...interface{})) {
	c.events.On(name, fn)
}

// Connect establishes the socket and authenticates. It blocks until ready or the
// auth timeout elapses.
func (c *Client) Connect() error {
	if c.getState() == model.StateReady {
		return nil
	}
	c.setState(model.StateConnecting)
	ready := make(chan error, 1)
	c.mu.Lock()
	c.readyWaiters = append(c.readyWaiters, ready)
	c.mu.Unlock()

	if err := c.transport.Connect(); err != nil {
		c.removeReadyWaiter(ready)
		return fmt.Errorf("连接网关失败: %w", err)
	}
	select {
	case err := <-ready:
		return err
	case <-time.After(c.authTimeout + c.heartbeatTO):
		c.removeReadyWaiter(ready)
		return errors.New("鉴权响应超时")
	}
}

func (c *Client) handleOpen() {
	c.setState(model.StateAuthenticating)
	go c.authenticate()
}

func (c *Client) authenticate() {
	c.setState(model.StateAuthenticating)
	waiter := make(chan authResult, 1)
	c.mu.Lock()
	c.authWaiters = append(c.authWaiters, waiter)
	c.mu.Unlock()

	frame := map[string]string{"type": "auth", "apiKey": c.apiKey, "version": c.version}
	c.logger.Frame("out", frame)
	if err := c.transport.Send(frame); err != nil {
		c.removeAuthWaiter(waiter)
		c.resolveReady(fmt.Errorf("发送鉴权帧失败: %w", err))
		return
	}

	select {
	case res := <-waiter:
		if res.ok {
			c.setState(model.StateReady)
			c.events.Emit("connected")
			c.resolveReady(nil)
		} else {
			c.setState(model.StateClosed)
			c.resolveReady(errors.New(res.msg))
		}
	case <-time.After(c.authTimeout):
		c.removeAuthWaiter(waiter)
		c.resolveReady(fmt.Errorf("鉴权响应超时（%s）", c.authTimeout))
	}
}

func (c *Client) handleClose() {
	c.mu.Lock()
	s := c.state
	c.mu.Unlock()
	if s == model.StateReady || s == model.StateAuthenticating {
		c.setState(model.StateReconnecting)
	} else {
		c.setState(model.StateClosed)
	}
	c.events.Emit("disconnected")
}

// Disconnect closes the connection and clears any pooled transport.
func (c *Client) Disconnect() {
	c.mu.Lock()
	c.state = model.StateClosed
	c.mu.Unlock()
	if c.transport != nil {
		c.transport.Close()
		c.transport = nil
	}
}

// GetState returns the current connection state.
func (c *Client) GetState() model.ConnectionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// IsConnected reports whether the client is authenticated and ready.
func (c *Client) IsConnected() bool {
	return c.getState() == model.StateReady
}

// GetLastFrom returns the sender of the most recent inbound message, or "".
func (c *Client) GetLastFrom() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastFrom
}

func (c *Client) setState(s model.ConnectionState) {
	c.mu.Lock()
	c.state = s
	c.mu.Unlock()
	c.events.Emit("state", s)
}

func (c *Client) setLastFrom(f string) {
	c.mu.Lock()
	c.lastFrom = f
	c.mu.Unlock()
}

func (c *Client) getState() model.ConnectionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// SendText sends a text message. Omit to (empty string) to deliver to the key
// owner; any non-empty to is rejected by the gateway.
func (c *Client) SendText(content, to string) (*model.SendResult, error) {
	return c.submit(message.BuildTextFrame(c.apiKey, content, to))
}

// Reply sends a text message back to the most recent inbound sender.
func (c *Client) Reply(content string) (*model.SendResult, error) {
	c.mu.Lock()
	last := c.lastFrom
	c.mu.Unlock()
	if last == "" {
		return &model.SendResult{Ok: false, Ack: nil, Error: "尚无入站消息，无法确定回信目标"}, nil
	}
	return c.SendText(content, last)
}

// SendMedia sends a rich-media message. The mediaUrl must first be obtained via
// UploadFile.
func (c *Client) SendMedia(opts message.MediaOptions) (*model.SendResult, error) {
	opts.APIKey = c.apiKey
	return c.submit(message.BuildMediaFrame(opts))
}

func (c *Client) submit(frame model.SendFrame) (*model.SendResult, error) {
	c.mu.Lock()
	ready := c.state == model.StateReady && c.transport != nil
	c.mu.Unlock()
	if !ready {
		return &model.SendResult{Ok: false, Ack: nil, Error: "未连接，请先调用 Connect()"}, nil
	}
	mid := frame.MessageID
	c.logger.Frame("out", frame)
	if err := c.transport.Send(frame); err != nil {
		return &model.SendResult{Ok: false, MessageID: mid, Ack: nil, Error: err.Error()}, nil
	}
	submittedAt := time.Now().UnixMilli()
	rejection := c.waitForRejection(mid)
	if rejection != "" {
		return &model.SendResult{
			Ok:              false,
			MessageID:       mid,
			SubmittedAt:     submittedAt,
			Ack:             nil,
			ServerRejection: rejection,
			Error:           rejection,
		}, nil
	}
	return &model.SendResult{Ok: true, MessageID: mid, SubmittedAt: submittedAt, Ack: nil}, nil
}

func (c *Client) waitForRejection(mid string) string {
	bucket := &sendBucket{}
	c.pendingSend.Store(mid, bucket)
	defer c.pendingSend.Delete(mid)
	time.Sleep(c.ackWait)

	bucket.mu.Lock()
	items := make([]string, len(bucket.items))
	copy(items, bucket.items)
	bucket.mu.Unlock()

	for _, text := range items {
		if len(text) > len(message.ErrorFramePrefix) && text[:len(message.ErrorFramePrefix)] == message.ErrorFramePrefix {
			msg := text[len(message.ErrorFramePrefix):]
			if known := message.MatchRejection(msg); known != nil {
				c.logger.Error("发送被服务端拒绝", known.Code+": "+known.Hint)
				return known.Code + ": " + known.Hint
			}
			return "SERVER_ERROR: " + msg
		}
		if known := message.MatchRejection(text); known != nil {
			c.logger.Error("服务端拒绝", known.Code+": "+known.Hint)
			return known.Code + ": " + known.Hint
		}
	}
	return ""
}

// UploadFile uploads a local file and returns the remote URL usable as mediaUrl.
// POST {uploadURL}/upload with multipart form (file + apiKey); a 10200 code with
// a data field indicates success.
func (c *Client) UploadFile(filePath, fileName string) (ok bool, remoteURL, errMsg string) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return false, "", fmt.Sprintf("读取文件失败: %v", err)
	}
	if fileName == "" {
		fileName = filepath.Base(filePath)
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		return false, "", err.Error()
	}
	if _, err := part.Write(data); err != nil {
		return false, "", err.Error()
	}
	if err := writer.WriteField("apiKey", c.apiKey); err != nil {
		return false, "", err.Error()
	}
	if err := writer.Close(); err != nil {
		return false, "", err.Error()
	}

	url := c.uploadURL + "/upload"
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		return false, "", err.Error()
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, "", err.Error()
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	c.logger.Debug("upload response", string(respBody)[:min(len(respBody), 300)])

	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    string `json:"data"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return false, "", fmt.Sprintf("解析上传响应失败: %v", err)
	}
	if out.Code == 10200 && out.Data != "" {
		return true, out.Data, ""
	}
	if out.Message != "" {
		return false, "", out.Message
	}
	return false, "", fmt.Sprintf("服务端错误码: %d", out.Code)
}

func (c *Client) handleFrame(raw string) {
	var sf model.ServerFrame
	if err := json.Unmarshal([]byte(raw), &sf); err != nil {
		c.logger.Error("收到非 JSON 帧", truncate(raw, 200))
		return
	}
	var rawMap map[string]interface{}
	_ = json.Unmarshal([]byte(raw), &rawMap)
	sf.Raw = rawMap
	c.logger.Frame("in", rawMap)
	c.transport.NotifyAlive()

	switch sf.Type {
	case "connected":
		c.logger.Debug("网关代理已就绪", sf.Message)
	case "auth_ok":
		c.resolveAuthWaiters(true, "")
	case "auth_failed":
		c.logger.Error("鉴权失败", sf.Message)
		c.resolveAuthWaiters(false, sf.Message)
	case "pong":
		c.events.Emit("heartbeat")
	case "error":
		if sf.Message != "" {
			c.forEachBucket(func(b *sendBucket) {
				b.mu.Lock()
				b.items = append(b.items, message.ErrorFramePrefix+sf.Message)
				b.mu.Unlock()
			})
		}
		c.events.Emit("server_error", sf)
	case "media_processed":
		c.events.Emit("media_processed", sf)
	case "message", "text_message", "media_message":
		if rej := message.MatchRejection(sf.Content); rej != nil {
			c.forEachBucket(func(b *sendBucket) {
				b.mu.Lock()
				b.items = append(b.items, sf.Content)
				b.mu.Unlock()
			})
			c.events.Emit("server_rejection", map[string]string{"code": rej.Code, "hint": rej.Hint})
			if c.pendingSendCount() == 0 {
				if m := message.ToInboundMessage(sf, logger.MaskAPIKey(c.apiKey)); m != nil {
					c.events.Emit("message", m)
				}
			}
			break
		}
		if m := message.ToInboundMessage(sf, logger.MaskAPIKey(c.apiKey)); m != nil {
			if m.From != "" {
				c.setLastFrom(m.From)
			}
			c.events.Emit("message", m)
		}
	default:
		c.logger.Debug("未知帧类型", sf.Type)
		c.events.Emit("unknown_frame", sf)
	}
}

func (c *Client) forEachBucket(fn func(*sendBucket)) {
	c.pendingSend.Range(func(_, v interface{}) bool {
		fn(v.(*sendBucket))
		return true
	})
}

func (c *Client) pendingSendCount() int {
	n := 0
	c.pendingSend.Range(func(_, _ interface{}) bool {
		n++
		return true
	})
	return n
}

func (c *Client) resolveAuthWaiters(ok bool, msg string) {
	c.mu.Lock()
	ws := c.authWaiters
	c.authWaiters = nil
	c.mu.Unlock()
	for _, w := range ws {
		w <- authResult{ok, msg}
	}
}

func (c *Client) removeAuthWaiter(target chan authResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.authWaiters[:0]
	for _, w := range c.authWaiters {
		if w != target {
			out = append(out, w)
		}
	}
	c.authWaiters = out
}

func (c *Client) resolveReady(err error) {
	c.mu.Lock()
	ws := c.readyWaiters
	c.readyWaiters = nil
	c.mu.Unlock()
	for _, w := range ws {
		w <- err
	}
}

func (c *Client) removeReadyWaiter(target chan error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.readyWaiters[:0]
	for _, w := range c.readyWaiters {
		if w != target {
			out = append(out, w)
		}
	}
	c.readyWaiters = out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
