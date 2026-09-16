// Package message implements frame construction, inbound normalization and
// server-side rejection matching for the gateway protocol.
package message

import (
	"math/rand"
	"regexp"
	"strconv"
	"time"

	"CM_JerryLn_Message/internal/model"
)

// ErrorFramePrefix marks a gateway error frame that invalidates an in-flight send.
const ErrorFramePrefix = "ERROR: "

const base36Chars = "0123456789abcdefghijklmnopqrstuvwxyz"

// GenerateMessageID builds a message id of the form msg_<ms>_<9 base36 chars>.
func GenerateMessageID() string {
	return "msg_" + strconv.FormatInt(time.Now().UnixMilli(), 10) + "_" + randBase36(9)
}

func randBase36(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = base36Chars[rand.Intn(len(base36Chars))]
	}
	return string(b)
}

// MediaOptions describes a rich-media send request.
type MediaOptions struct {
	APIKey        string
	MediaType     model.MediaType
	MediaURL      string
	Content       string
	To            string
	ThumbnailURL  string
	MediaFileName string
	MediaSize     int64
	MediaMimeType string
}

// BuildTextFrame constructs a text send frame. When to is empty the field is
// omitted, which (per gateway behavior) delivers the message to the key owner.
func BuildTextFrame(apiKey, content, to string) model.SendFrame {
	f := model.SendFrame{
		Type:      "send",
		APIKey:    apiKey,
		Content:   content,
		MessageID: GenerateMessageID(),
	}
	if to != "" {
		f.To = to
	}
	return f
}

// BuildMediaFrame constructs a rich-media send frame. The mediaUrl must first be
// obtained via an HTTP upload.
func BuildMediaFrame(opts MediaOptions) model.SendFrame {
	f := model.SendFrame{
		Type:      "send",
		APIKey:    opts.APIKey,
		MediaType: opts.MediaType,
		MediaURL:  opts.MediaURL,
		Content:   opts.Content,
		MessageID: GenerateMessageID(),
	}
	if opts.To != "" {
		f.To = opts.To
	}
	if opts.ThumbnailURL != "" {
		f.ThumbnailURL = opts.ThumbnailURL
	}
	if opts.MediaFileName != "" {
		f.MediaFileName = opts.MediaFileName
	}
	if opts.MediaSize != 0 {
		f.MediaSize = opts.MediaSize
	}
	if opts.MediaMimeType != "" {
		f.MediaMimeType = opts.MediaMimeType
	}
	return f
}

// Rejection describes a known server-side hint text.
type Rejection struct {
	Pattern *regexp.Regexp
	Code    string
	Hint    string
}

// KnownRejections are server hints observed on the live gateway. They are not
// error codes; the gateway returns them as plain text in message/error frames.
var KnownRejections = []Rejection{
	{
		Pattern: regexp.MustCompile(`不支持给他人发送消息|省略 to 字段即可发给本人|只允许发给 API Key 本人`),
		Code:    "SEND_TO_OTHERS_UNSUPPORTED",
		Hint:    "该通道只允许发给 API Key 本人。省略 to 字段即可发给本人。",
	},
	{
		Pattern: regexp.MustCompile(`文本内容不能为空`),
		Code:    "EMPTY_CONTENT",
		Hint:    "content 不能为空字符串。",
	},
}

// MatchRejection returns the first matching known rejection for the given text.
func MatchRejection(content string) *Rejection {
	if content == "" {
		return nil
	}
	for i := range KnownRejections {
		if KnownRejections[i].Pattern.MatchString(content) {
			return &KnownRejections[i]
		}
	}
	return nil
}

// ToInboundMessage normalizes a server frame into an InboundMessage. Non-message
// frames yield nil.
func ToInboundMessage(f model.ServerFrame, fallbackFrom string) *model.InboundMessage {
	if f.Type != "message" && f.Type != "text_message" && f.Type != "media_message" {
		return nil
	}
	id := f.MessageID
	if id == "" {
		id = f.ID
	}
	if id == "" {
		id = strconv.FormatInt(f.Timestamp, 10)
	}
	from := f.From
	if from == "" {
		from = fallbackFrom
	}
	ts := f.Timestamp
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	return &model.InboundMessage{
		ID:            id,
		From:          from,
		Content:       f.Content,
		Timestamp:     ts,
		MediaType:     f.MediaType,
		MediaURL:      f.MediaURL,
		MediaFileName: f.MediaFileName,
		ThumbnailURL:  f.ThumbnailURL,
		MediaSize:     f.MediaSize,
		MediaMimeType: f.MediaMimeType,
		Raw:           f.Raw,
	}
}
