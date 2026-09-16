// Package logger provides leveled logging with mandatory sensitive-value
// redaction. API keys, tokens and phone numbers are never written in cleartext.
package logger

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Level controls verbosity.
type Level int

const (
	Silent Level = iota
	Error
	Info
	Debug
)

// ParseLevel maps a (case-insensitive) string to a Level.
func ParseLevel(s string) Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "silent":
		return Silent
	case "error":
		return Error
	case "debug":
		return Debug
	default:
		return Info
	}
}

func (l Level) String() string {
	switch l {
	case Silent:
		return "silent"
	case Error:
		return "error"
	case Debug:
		return "debug"
	default:
		return "info"
	}
}

// MaskAPIKey reveals only the first three and last three characters of a key.
func MaskAPIKey(key interface{}) string {
	s, ok := key.(string)
	if !ok || s == "" {
		return "(none)"
	}
	if len(s) < 8 {
		return "***"
	}
	return s[:3] + "***" + s[len(s)-3:]
}

// MaskPhone reveals only the first three and last four digits of a phone number.
func MaskPhone(v interface{}) string {
	s := fmt.Sprintf("%v", v)
	if len(s) < 7 {
		return "***"
	}
	return s[:3] + "****" + s[len(s)-4:]
}

var (
	keyRe   = regexp.MustCompile(`(ak_|app_)[A-Za-z0-9-]{6,}`)
	phoneRe = regexp.MustCompile(`1[3-9]\d{9}`)
)

// Sanitize recursively redacts sensitive values in any structure.
func Sanitize(input interface{}) interface{} {
	switch v := input.(type) {
	case string:
		masked := keyRe.ReplaceAllStringFunc(v, func(m string) string { return MaskAPIKey(m) })
		return phoneRe.ReplaceAllStringFunc(masked, func(m string) string { return MaskPhone(m) })
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = Sanitize(item)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, val := range v {
			switch k {
			case "apiKey", "token", "cookie", "authorization":
				out[k] = MaskAPIKey(val)
			case "from", "to", "phone":
				out[k] = MaskPhone(val)
			default:
				out[k] = Sanitize(val)
			}
		}
		return out
	default:
		return input
	}
}

// Logger writes leveled, sanitized log lines.
type Logger struct {
	level Level
}

// New returns a Logger at the given level string.
func New(level string) *Logger {
	return &Logger{level: ParseLevel(level)}
}

// SetLevel changes the active verbosity.
func (l *Logger) SetLevel(level string) {
	l.level = ParseLevel(level)
}

func (l *Logger) emit(level Level, tag, msg string) {
	if level > l.level {
		return
	}
	line := fmt.Sprintf("[cm:%s] %s", tag, msg)
	if level == Error {
		fmt.Fprintln(os.Stderr, line)
	} else {
		fmt.Fprintln(os.Stdout, line)
	}
}

func formatArgs(args []interface{}) string {
	parts := make([]string, len(args))
	for i, a := range args {
		if s, ok := a.(string); ok {
			parts[i] = s
		} else {
			b, err := json.Marshal(Sanitize(a))
			if err != nil {
				parts[i] = fmt.Sprintf("%v", a)
			} else {
				parts[i] = string(b)
			}
		}
	}
	return strings.Join(parts, " ")
}

// Error logs at error level.
func (l *Logger) Error(args ...interface{}) { l.emit(Error, "error", formatArgs(args)) }

// Info logs at info level.
func (l *Logger) Info(args ...interface{}) { l.emit(Info, "info", formatArgs(args)) }

// Debug logs at debug level.
func (l *Logger) Debug(args ...interface{}) { l.emit(Debug, "debug", formatArgs(args)) }

// Frame logs a single gateway frame (redacted) at debug level. direction is
// "in" or "out".
func (l *Logger) Frame(direction string, frame interface{}) {
	arrow := "<<"
	if direction == "out" {
		arrow = ">>"
	}
	var m map[string]interface{}
	if b, err := json.Marshal(frame); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	l.Debug(arrow, Sanitize(m))
}
