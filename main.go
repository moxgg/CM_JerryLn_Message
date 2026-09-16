// Command cm is the stand-alone CLI for the carrier gateway client.
//
// Usage:
//
//	cm status  [--key ak_xxx] [--debug]
//	cm send "内容" [--to <目标>] [--key ak_xxx] [--debug]
//	cm listen  [--seconds 60] [--key ak_xxx] [--debug]
//	cm upload <文件路径> [--key ak_xxx] [--debug]
//	cm test    [--key ak_xxx]
//	cm serve   (启动 HTTP API)
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"CM_JerryLn_Message/internal/client"
	"CM_JerryLn_Message/internal/config"
	"CM_JerryLn_Message/internal/logger"
	"CM_JerryLn_Message/internal/model"
	"CM_JerryLn_Message/internal/server"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		return
	}
	cmd := os.Args[1]
	pos, flags := parseArgs(os.Args[2:])
	switch cmd {
	case "status", "send", "listen", "upload", "test", "serve":
		run(cmd, pos, flags)
	default:
		printUsage()
	}
}

func parseArgs(args []string) (pos []string, flags map[string]string) {
	flags = map[string]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") {
			key := strings.TrimPrefix(a, "--")
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				flags[key] = args[i+1]
				i++
			} else {
				flags[key] = "true"
			}
		} else {
			pos = append(pos, a)
		}
	}
	return
}

func resolveKey(flags map[string]string) string {
	if k, ok := flags["key"]; ok && k != "" {
		return k
	}
	return config.Read().APIKey
}

func newClient(key, debug string) *client.Client {
	lvl := "info"
	if debug == "true" {
		lvl = "debug"
	}
	c, err := client.New(client.Options{APIKey: key, LogLevel: lvl})
	if err != nil {
		fmt.Fprintln(os.Stderr, "初始化失败:", err.Error())
		os.Exit(1)
	}
	return c
}

func run(cmd string, pos []string, flags map[string]string) {
	switch cmd {
	case "status":
		key := resolveKey(flags)
		c := newClient(key, flags["debug"])
		if err := c.Connect(); err != nil {
			fmt.Println("连接失败:", err.Error())
			os.Exit(1)
		}
		defer c.Disconnect()
		fmt.Println("API Key :", logger.MaskAPIKey(key))
		fmt.Println("状态    :", c.GetState())
		fmt.Println("已鉴权  :", c.IsConnected())
		fmt.Println("最近来源:", orDash(c.GetLastFrom()))

	case "send":
		if len(pos) < 1 {
			fmt.Println("用法: cm send \"内容\" [--to <目标>]")
			os.Exit(1)
		}
		key := resolveKey(flags)
		c := newClient(key, flags["debug"])
		if err := c.Connect(); err != nil {
			fmt.Println("连接失败:", err.Error())
			os.Exit(1)
		}
		defer c.Disconnect()
		res, err := c.SendText(pos[0], flags["to"])
		if err != nil {
			fmt.Println("错误:", err.Error())
			os.Exit(1)
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		if res.Ok {
			fmt.Println("✅ 已提交（服务端无 ACK，ok 仅代表写入成功，请以手机是否收到为准）")
		} else {
			fmt.Println("❌ 提交失败:", orString(res.Error, res.ServerRejection))
		}

	case "listen":
		key := resolveKey(flags)
		seconds := 60
		if s, ok := flags["seconds"]; ok {
			if n, err := strconv.Atoi(s); err == nil {
				seconds = n
			}
		}
		c := newClient(key, flags["debug"])
		c.On("message", func(args ...interface{}) {
			if m, ok := args[0].(*model.InboundMessage); ok {
				b, _ := json.MarshalIndent(m, "", "  ")
				fmt.Println("\n📥 入站消息")
				fmt.Println(string(b))
			}
		})
		c.On("server_rejection", func(args ...interface{}) {
			fmt.Println("⚠️ 服务端拒绝:", fmt.Sprintf("%v", args[0]))
		})
		c.On("error", func(args ...interface{}) {
			if e, ok := args[0].(error); ok {
				fmt.Println("[error]", e.Error())
			}
		})
		if err := c.Connect(); err != nil {
			fmt.Println("连接失败:", err.Error())
			os.Exit(1)
		}
		fmt.Printf("已连接，监听 %ds...（用手机给通道发条消息试试）\n", seconds)
		time.Sleep(time.Duration(seconds) * time.Second)
		fmt.Println("最近来源:", orDash(c.GetLastFrom()))
		c.Disconnect()

	case "upload":
		if len(pos) < 1 {
			fmt.Println("用法: cm upload <文件路径>")
			os.Exit(1)
		}
		key := resolveKey(flags)
		c := newClient(key, flags["debug"])
		if err := c.Connect(); err != nil {
			fmt.Println("连接失败:", err.Error())
			os.Exit(1)
		}
		defer c.Disconnect()
		ok, url, errMsg := c.UploadFile(pos[0], "")
		if ok {
			fmt.Println("✅ mediaUrl:", url)
		} else {
			fmt.Println("❌", errMsg)
		}

	case "test":
		runSelfTest(flags)

	case "serve":
		runServe()
	}
}

func runSelfTest(flags map[string]string) {
	key := resolveKey(flags)
	cases := []struct {
		name, content, to string
	}{
		{"中文消息", "【CM 自检】中文消息测试", ""},
		{"Emoji 消息", "【CM 自检】Emoji 🚀✅🧧 测试", ""},
		{"特殊字符", "【CM 自检】<>&\"'\\n\\t%$#@!", ""},
		{"空消息", "", ""},
		{"超长消息(2000字)", "【CM 自检】" + strings.Repeat("长", 2000), ""},
		{"重复发送#1", "【CM 自检】重复发送测试", ""},
		{"重复发送#2", "【CM 自检】重复发送测试", ""},
		{"指定 to=self（预期被拒）", "【CM 自检】to 语义测试", "self"},
	}
	c := newClient(key, "false")
	c.SetLogLevel("error")
	if err := c.Connect(); err != nil {
		fmt.Println("连接失败:", err.Error())
		os.Exit(1)
	}
	defer c.Disconnect()
	fmt.Println("=== CM 自检套件 ===")
	for _, cs := range cases {
		t0 := time.Now()
		res, err := c.SendText(cs.content, cs.to)
		dt := time.Since(t0).Milliseconds()
		if err != nil {
			fmt.Printf("❌ %-24s %dms 异常: %v\n", cs.name, dt, err)
			continue
		}
		if res.Ok {
			fmt.Printf("✅ %-24s %dms  messageId=%s\n", cs.name, dt, orDash(res.MessageID))
		} else {
			fmt.Printf("❌ %-24s %dms  %s\n", cs.name, dt, orString(res.Error, res.ServerRejection))
		}
	}
	fmt.Println("\n--- 错误 Key 用例 ---")
	bad, err := client.New(client.Options{
		APIKey:        "ak_00000000-0000-0000-0000-000000000000",
		LogLevel:      "error",
		AutoReconnect: false,
	})
	if err != nil {
		fmt.Println("构造失败:", err.Error())
		return
	}
	if e := bad.Connect(); e != nil {
		fmt.Println("✅ 错误 Key 被拒绝:", e.Error())
	} else {
		fmt.Println("❌ 错误 Key 竟然通过了鉴权（需复核）")
	}
	bad.Disconnect()
}

func runServe() {
	srv := server.New()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		if err := srv.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "服务异常:", err.Error())
		}
	}()
	<-ctx.Done()
	fmt.Println("\n正在关闭...")
	srv.Shutdown()
	os.Exit(0)
}

func printUsage() {
	fmt.Print(`CM 消息通道客户端

  cm status              检查 Key 与连接状态
  cm send "内容"          发送文本（省略 --to 即发给本人）
  cm listen              监听入站消息（--seconds N）
  cm upload <文件>        上传文件获取 mediaUrl
  cm test                运行自检套件
  cm serve               启动 HTTP API 服务

选项:
  --key <ak_xxx>        显式指定 API Key（否则读取 CM_API_KEY / .env）
  --to <目标>           发送目标（省略则发给本人）
  --seconds <N>         listen 监听秒数（默认 60）
  --debug               开启调试日志
`)
}

func orDash(s string) string {
	if s == "" {
		return "(无)"
	}
	return s
}

func orString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
