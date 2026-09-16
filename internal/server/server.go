// Package server exposes the client as a small HTTP API: status, connectivity
// test, send and an in-memory (redacted) log endpoint. The same apiKey reuses a
// single long-lived connection.
package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"CM_JerryLn_Message/internal/client"
	"CM_JerryLn_Message/internal/config"
	"CM_JerryLn_Message/internal/logger"
	"CM_JerryLn_Message/internal/model"
)

// LogEntry is a single redacted log line.
type LogEntry struct {
	At    string `json:"at"`
	Level string `json:"level"`
	Msg   string `json:"message"`
}

const maxLogs = 500

// Server is the HTTP API host.
type Server struct {
	cfg     config.Config
	mu      sync.Mutex
	logs    []LogEntry
	clients sync.Map // apiKey -> *client.Client
}

// New builds a Server with configuration resolved at startup.
func New() *Server {
	return &Server{cfg: config.Read()}
}

func (s *Server) log(level, msg string) {
	s.mu.Lock()
	s.logs = append(s.logs, LogEntry{At: time.Now().UTC().Format(time.RFC3339), Level: level, Msg: msg})
	if len(s.logs) > maxLogs {
		s.logs = s.logs[len(s.logs)-maxLogs:]
	}
	s.mu.Unlock()
}

// getClient returns a connected client for apiKey, creating or reconnecting as
// needed. It returns nil for an invalid (empty) key.
func (s *Server) getClient(apiKey string) *client.Client {
	if apiKey == "" {
		return nil
	}
	if v, ok := s.clients.Load(apiKey); ok {
		c := v.(*client.Client)
		if c.IsConnected() {
			return c
		}
		c.Disconnect()
	}
	c, err := client.New(client.Options{APIKey: apiKey, LogLevel: "error"})
	if err != nil {
		return nil
	}
	c.On("message", func(args ...interface{}) {
		if m, ok := args[0].(*model.InboundMessage); ok {
			s.log("inbound", sanitizeJSON(m))
		}
	})
	c.On("error", func(args ...interface{}) {
		if e, ok := args[0].(error); ok {
			s.log("error", e.Error())
		}
	})
	s.clients.Store(apiKey, c)
	return c
}

// Handler returns the HTTP handler with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/test", s.handleTest)
	mux.HandleFunc("/api/send", s.handleSend)
	mux.HandleFunc("/api/logs", s.handleLogs)
	return mux
}

// Run starts listening. It blocks until the process is signalled. The caller is
// responsible for graceful shutdown via Shutdown.
func (s *Server) Run() error {
	port := s.cfg.Port
	if port == 0 {
		port = 8787
	}
	fmt.Printf("CM HTTP API 已启动: http://127.0.0.1:%d\n", port)
	fmt.Printf("  已加载 Key: %s\n", logger.MaskAPIKey(s.cfg.APIKey))
	fmt.Println("  路由: GET /api/status  POST /api/test  POST /api/send  GET /api/logs")
	return http.ListenAndServe(fmt.Sprintf(":%d", port), s.Handler())
}

// Shutdown disconnects all pooled clients.
func (s *Server) Shutdown() {
	s.clients.Range(func(_, v interface{}) bool {
		v.(*client.Client).Disconnect()
		return true
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"success": false, "error": "方法不允许"})
		return
	}
	entries := []map[string]interface{}{}
	s.clients.Range(func(k, v interface{}) bool {
		apiKey := k.(string)
		c := v.(*client.Client)
		entries = append(entries, map[string]interface{}{
			"apiKey":    logger.MaskAPIKey(apiKey),
			"state":     c.GetState(),
			"connected": c.IsConnected(),
			"lastFrom":  ternary(c.GetLastFrom() != "", "***已捕获***", nil),
		})
		return true
	})
	s.writeJSON(w, http.StatusOK, map[string]interface{}{
		"success":          true,
		"server":           map[string]interface{}{"port": orPort(s.cfg.Port)},
		"envKeyConfigured": s.cfg.APIKey != "",
		"envKey":           logger.MaskAPIKey(s.cfg.APIKey),
		"serverUrl":        s.cfg.ServerURL,
		"connections":      entries,
	})
}

func (s *Server) handleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"success": false, "error": "方法不允许"})
		return
	}
	body := readJSON(r)
	apiKey := strOr(body["apiKey"], s.cfg.APIKey)
	if apiKey == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "未提供 apiKey"})
		return
	}
	s.log("test", "连通性测试 "+logger.MaskAPIKey(apiKey))
	c := s.getClient(apiKey)
	if c == nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "无效的 apiKey"})
		return
	}
	if err := c.Connect(); err != nil {
		s.writeJSON(w, http.StatusOK, map[string]interface{}{"success": false, "error": err.Error()})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]interface{}{
		"success":       true,
		"apiKey":        logger.MaskAPIKey(apiKey),
		"state":         c.GetState(),
		"authenticated": c.IsConnected(),
	})
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"success": false, "error": "方法不允许"})
		return
	}
	body := readJSON(r)
	apiKey := strOr(body["apiKey"], s.cfg.APIKey)
	if apiKey == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "未提供 apiKey"})
		return
	}
	title, _ := body["title"].(string)
	content, _ := body["content"].(string)
	to := strOr(body["to"], "")
	text := content
	if title != "" {
		text = title + "\n" + content
	}
	if strings.TrimSpace(text) == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "content 不能为空"})
		return
	}
	c := s.getClient(apiKey)
	if c == nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "无效的 apiKey"})
		return
	}
	if err := c.Connect(); err != nil {
		s.writeJSON(w, http.StatusOK, map[string]interface{}{"success": false, "error": err.Error()})
		return
	}
	res, err := c.SendText(text, to)
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]interface{}{"success": false, "error": err.Error()})
		return
	}
	level := "send"
	if !res.Ok {
		level = "send_failed"
	}
	s.log(level, logger.MaskAPIKey(apiKey)+" "+(strOr(res.MessageID, ""))+" "+(strOr(res.Error, "")))
	s.writeJSON(w, http.StatusOK, map[string]interface{}{
		"success":         res.Ok,
		"messageId":       res.MessageID,
		"submittedAt":     res.SubmittedAt,
		"serverRejection": res.ServerRejection,
		"error":           res.Error,
		"ack":             res.Ack,
		"note":            "服务端无送达回执，success 仅代表已提交",
		"raw":             res,
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"success": false, "error": "方法不允许"})
		return
	}
	limit := 100
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 && n < maxLogs {
			limit = n
		}
	}
	s.mu.Lock()
	recent := s.logs
	if len(recent) > limit {
		recent = recent[len(recent)-limit:]
	}
	out := make([]LogEntry, len(recent))
	copy(out, recent)
	total := len(s.logs)
	s.mu.Unlock()
	s.writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "total": total, "logs": out})
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, body interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	b, _ := json.Marshal(sanitize(body))
	_, _ = w.Write(b)
}

func readJSON(r *http.Request) map[string]interface{} {
	out := map[string]interface{}{}
	if r.Body == nil {
		return out
	}
	_ = json.NewDecoder(r.Body).Decode(&out)
	return out
}

func sanitize(v interface{}) interface{} {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return logger.Sanitize(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return v
		}
		var m map[string]interface{}
		if err := json.Unmarshal(b, &m); err != nil {
			return v
		}
		return logger.Sanitize(m)
	}
}

func sanitizeJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	var m map[string]interface{}
	_ = json.Unmarshal(b, &m)
	out, err := json.Marshal(logger.Sanitize(m))
	if err != nil {
		return string(b)
	}
	return string(out)
}

func strOr(v interface{}, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

func orPort(p int) int {
	if p == 0 {
		return 8787
	}
	return p
}

func ternary(cond bool, a, b interface{}) interface{} {
	if cond {
		return a
	}
	return b
}
