package client

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"CM_JerryLn_Message/internal/logger"
	"CM_JerryLn_Message/internal/message"
	"CM_JerryLn_Message/internal/model"
)

func TestMaskAPIKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "(none)"},
		{"short", "***"},
		{"ak_1234567890abcdef", "ak_***def"},
	}
	for _, c := range cases {
		if got := logger.MaskAPIKey(c.in); got != c.want {
			t.Errorf("MaskAPIKey(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMaskPhone(t *testing.T) {
	if got := logger.MaskPhone("13800138000"); got != "138****8000" {
		t.Errorf("MaskPhone = %q, want 138****8000", got)
	}
	if got := logger.MaskPhone("123"); got != "***" {
		t.Errorf("MaskPhone(short) = %q, want ***", got)
	}
}

func TestSanitize(t *testing.T) {
	in := map[string]interface{}{
		"apiKey": "ak_abcdefghijklmnop",
		"token":  "secret-token",
		"from":   "13912345678",
		"note":   "key ak_abcdefghijklmnop inside text and 13700001111",
	}
	out := logger.Sanitize(in).(map[string]interface{})
	if out["apiKey"] != "ak_***nop" {
		t.Errorf("apiKey not masked: %v", out["apiKey"])
	}
	if out["token"] != "sec***ken" {
		t.Errorf("token not masked: %v", out["token"])
	}
	if out["from"] != "139****5678" {
		t.Errorf("from not masked: %v", out["from"])
	}
	note := out["note"].(string)
	if strings.Contains(note, "ak_abcdefghijklmnop") || strings.Contains(note, "13700001111") {
		t.Errorf("note still contains sensitive data: %q", note)
	}
}

func TestGenerateMessageID(t *testing.T) {
	re := regexp.MustCompile(`^msg_\d+_[0-9a-z]{9}$`)
	seen := map[string]bool{}
	for i := 0; i < 5000; i++ {
		id := message.GenerateMessageID()
		if !re.MatchString(id) {
			t.Fatalf("unexpected message id format: %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate message id: %q", id)
		}
		seen[id] = true
	}
}

func TestBuildTextFrameOmitTo(t *testing.T) {
	f := message.BuildTextFrame("ak_abcdefghijklmnop", "hello", "")
	b, _ := json.Marshal(f)
	var m map[string]interface{}
	_ = json.Unmarshal(b, &m)
	if _, ok := m["to"]; ok {
		t.Errorf("to should be omitted when empty, got %s", string(b))
	}
	if m["type"] != "send" || m["content"] != "hello" {
		t.Errorf("unexpected frame: %s", string(b))
	}
}

func TestBuildTextFrameWithTo(t *testing.T) {
	f := message.BuildTextFrame("ak_abcdefghijklmnop", "hi", "self")
	b, _ := json.Marshal(f)
	var m map[string]interface{}
	_ = json.Unmarshal(b, &m)
	if m["to"] != "self" {
		t.Errorf("to should be present, got %s", string(b))
	}
}

func TestBuildMediaFrame(t *testing.T) {
	opts := message.MediaOptions{
		APIKey:        "ak_abcdefghijklmnop",
		MediaType:     model.MediaImage,
		MediaURL:      "https://example.com/a.png",
		Content:       "图片",
		ThumbnailURL:  "https://example.com/t.png",
		MediaFileName: "a.png",
		MediaSize:     1234,
		MediaMimeType: "image/png",
	}
	f := message.BuildMediaFrame(opts)
	if f.Type != "send" || f.MediaType != model.MediaImage || f.MediaURL != "https://example.com/a.png" {
		t.Errorf("media frame fields wrong: %+v", f)
	}
	if f.MediaSize != 1234 || f.MediaMimeType != "image/png" || f.ThumbnailURL != "https://example.com/t.png" {
		t.Errorf("media frame optional fields wrong: %+v", f)
	}
}

func TestMatchRejection(t *testing.T) {
	cases := []struct {
		text string
		code string
	}{
		{"目前sms channel不支持给他人发送消息", "SEND_TO_OTHERS_UNSUPPORTED"},
		{"该通道只允许发给 API Key 本人。省略 to 字段即可发给本人。", "SEND_TO_OTHERS_UNSUPPORTED"},
		{"文本内容不能为空", "EMPTY_CONTENT"},
		{"一条普通消息", ""},
		{"", ""},
	}
	for _, c := range cases {
		r := message.MatchRejection(c.text)
		got := ""
		if r != nil {
			got = r.Code
		}
		if got != c.code {
			t.Errorf("MatchRejection(%q) = %q, want %q", c.text, got, c.code)
		}
	}
}

func TestNewRejectsBadKey(t *testing.T) {
	if _, err := New(Options{APIKey: ""}); err == nil {
		t.Error("expected error for empty key")
	}
	if _, err := New(Options{APIKey: "badkey"}); err == nil {
		t.Error("expected error for key without ak_/app_ prefix")
	}
	c, err := New(Options{APIKey: "ak_abcdefghijklmnop"})
	if err != nil {
		t.Errorf("unexpected error for valid key: %v", err)
	}
	if c == nil {
		t.Error("client should not be nil")
	}
}

func TestToInboundMessage(t *testing.T) {
	sf := model.ServerFrame{Type: "text_message", Content: "hi", From: "13912345678", MessageID: "m1", Timestamp: 123}
	m := message.ToInboundMessage(sf, "fallback")
	if m == nil || m.Content != "hi" || m.From != "13912345678" || m.ID != "m1" {
		t.Errorf("ToInboundMessage failed: %+v", m)
	}
	nonMsg := model.ServerFrame{Type: "pong"}
	if message.ToInboundMessage(nonMsg, "x") != nil {
		t.Error("non-message frame should yield nil")
	}
}

func TestSendResultACKIsNull(t *testing.T) {
	var r model.SendResult
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), `"ack":null`) == false {
		t.Errorf("Ack should serialize to null, got %s", string(b))
	}
}
