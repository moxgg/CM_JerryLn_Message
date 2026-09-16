// Package model defines the protocol types for the carrier gateway client.
//
// All field names and behaviors are derived from the live gateway protocol
// observation: a secured WebSocket carrying JSON text frames.
package model

// MediaType enumerates the rich-media payload kinds accepted by the gateway.
type MediaType string

const (
	MediaImage MediaType = "IMAGE"
	MediaVideo MediaType = "VIDEO"
	MediaAudio MediaType = "AUDIO"
	MediaFile  MediaType = "FILE"
	MediaText  MediaType = "TEXT"
)

// ConnectionState is the lifecycle state of a client connection.
type ConnectionState string

const (
	StateIdle           ConnectionState = "idle"
	StateConnecting     ConnectionState = "connecting"
	StateAuthenticating ConnectionState = "authenticating"
	StateReady          ConnectionState = "ready"
	StateReconnecting   ConnectionState = "reconnecting"
	StateClosed         ConnectionState = "closed"
)

// ServerFrame is a message received from the gateway.
type ServerFrame struct {
	Type          string                 `json:"type"`
	Message       string                 `json:"message,omitempty"`
	MessageID     string                 `json:"messageId,omitempty"`
	ID            string                 `json:"id,omitempty"`
	From          string                 `json:"from,omitempty"`
	Content       string                 `json:"content,omitempty"`
	Timestamp     int64                  `json:"timestamp,omitempty"`
	MediaType     string                 `json:"mediaType,omitempty"`
	MediaURL      string                 `json:"mediaUrl,omitempty"`
	MediaFileName string                 `json:"mediaFileName,omitempty"`
	ThumbnailURL  string                 `json:"thumbnailUrl,omitempty"`
	MediaSize     int64                  `json:"mediaSize,omitempty"`
	MediaMimeType string                 `json:"mediaMimeType,omitempty"`
	APIKey        string                 `json:"apiKey,omitempty"`
	Raw           map[string]interface{} `json:"-"`
}

// SendFrame is a message sent to the gateway. Text and rich-media both use
// type "send"; the discriminator is the presence of media fields.
type SendFrame struct {
	Type          string    `json:"type"`
	APIKey        string    `json:"apiKey"`
	To            string    `json:"to,omitempty"`
	Content       string    `json:"content,omitempty"`
	MessageID     string    `json:"messageId"`
	MediaType     MediaType `json:"mediaType,omitempty"`
	MediaURL      string    `json:"mediaUrl,omitempty"`
	ThumbnailURL  string    `json:"thumbnailUrl,omitempty"`
	MediaFileName string    `json:"mediaFileName,omitempty"`
	MediaSize     int64     `json:"mediaSize,omitempty"`
	MediaMimeType string    `json:"mediaMimeType,omitempty"`
}

// InboundMessage is a normalized inbound message delivered to subscribers.
type InboundMessage struct {
	ID            string                 `json:"id"`
	From          string                 `json:"from"`
	Content       string                 `json:"content"`
	Timestamp     int64                  `json:"timestamp"`
	MediaType     string                 `json:"mediaType,omitempty"`
	MediaURL      string                 `json:"mediaUrl,omitempty"`
	MediaFileName string                 `json:"mediaFileName,omitempty"`
	ThumbnailURL  string                 `json:"thumbnailUrl,omitempty"`
	MediaSize     int64                  `json:"mediaSize,omitempty"`
	MediaMimeType string                 `json:"mediaMimeType,omitempty"`
	Raw           map[string]interface{} `json:"raw"`
}

// SendResult reports the outcome of a single send operation.
type SendResult struct {
	// Ok is true only when the frame was written to the socket. It does NOT
	// mean the peer received the message.
	Ok bool `json:"ok"`
	// MessageID echoes the id assigned to the sent frame.
	MessageID string `json:"messageId,omitempty"`
	// SubmittedAt is the local epoch-millis when the frame was written.
	SubmittedAt int64 `json:"submittedAt,omitempty"`
	// ServerRejection is a known rejection reason captured within the ack
	// window, if any.
	ServerRejection string `json:"serverRejection,omitempty"`
	// Ack is always nil: the gateway does not implement a send acknowledgement.
	Ack interface{} `json:"ack"`
	// Error carries a client- or server-side failure description.
	Error string `json:"error,omitempty"`
}
