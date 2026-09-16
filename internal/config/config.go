// Package config resolves runtime configuration from environment variables and
// an optional .env file. Explicit environment variables take precedence over
// values loaded from .env.
package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// Config holds the resolved runtime configuration.
type Config struct {
	APIKey    string
	ServerURL string
	UploadURL string
	Version   string
	Port      int
}

// LoadEnvFile parses a minimal KEY=VALUE .env file, skipping blank lines and
// lines beginning with '#'. A missing file yields an empty map.
func LoadEnvFile(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		out[key] = val
	}
	return out
}

// Read resolves the configuration: explicit environment variables win over the
// .env file.
func Read() Config {
	file := LoadEnvFile(".env")
	get := func(k string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return file[k]
	}
	c := Config{
		APIKey:    get("CM_API_KEY"),
		ServerURL: get("CM_SERVER_URL"),
		UploadURL: get("CM_UPLOAD_URL"),
		Version:   get("CM_VERSION"),
	}
	if p := get("CM_PORT"); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			c.Port = n
		}
	}
	return c
}
