// Command basic demonstrates the minimal SDK usage: connect, send a text message
// to the key owner, and print the result.
package main

import (
	"fmt"
	"os"

	"CM_JerryLn_Message/internal/client"
	"CM_JerryLn_Message/internal/config"
)

func main() {
	key := config.Read().APIKey
	if key == "" {
		fmt.Println("设置环境变量 CM_API_KEY 或 .env 中的 CM_API_KEY 后运行本示例")
		os.Exit(0)
	}
	c, err := client.New(client.Options{APIKey: key})
	if err != nil {
		fmt.Println("初始化失败:", err)
		os.Exit(1)
	}
	if err := c.Connect(); err != nil {
		fmt.Println("连接失败:", err)
		os.Exit(1)
	}
	defer c.Disconnect()

	res, err := c.SendText("你好，这是来自 CM_JerryLn_Message 的测试消息", "")
	if err != nil {
		fmt.Println("发送错误:", err)
		os.Exit(1)
	}
	fmt.Printf("提交结果: ok=%v messageId=%s\n", res.Ok, res.MessageID)
	fmt.Println("提示: 服务端无送达回执，ok=true 仅代表帧已写入，请以手机是否收到为准。")
}
