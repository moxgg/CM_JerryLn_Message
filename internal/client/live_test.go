package client

import (
	"os"
	"testing"
	"time"

	"CM_JerryLn_Message/internal/config"
)

// TestLiveConnectivityAndSend runs against the real gateway. It is skipped unless
// CM_LIVE=1 is set AND a key is available (env CM_API_KEY or .env). Never commit
// a real key; the .env file is gitignored.
func TestLiveConnectivityAndSend(t *testing.T) {
	if os.Getenv("CM_LIVE") != "1" {
		t.Skip("set CM_LIVE=1 to run the live gateway test")
	}
	key := config.Read().APIKey
	if key == "" {
		t.Skip("no CM_API_KEY configured; skipping live test")
	}
	c, err := New(Options{APIKey: key, LogLevel: "info"})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	if err := c.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer c.Disconnect()
	if !c.IsConnected() {
		t.Fatal("expected connected state after Connect")
	}

	res, err := c.SendText("【CM 自检】实时连通性测试 "+time.Now().Format("15:04:05"), "")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	t.Logf("send result: ok=%v messageId=%s rejection=%s error=%s", res.Ok, res.MessageID, res.ServerRejection, res.Error)
	if !res.Ok && res.ServerRejection == "" && res.Error == "" {
		t.Fatal("send reported not-ok with no diagnostic; unexpected")
	}
}
