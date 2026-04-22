package main

import (
	"flag"
	"fmt"
	"log"

	"clai/internal/config"
	"clai/internal/server"
)

func main() {
	configPath := flag.String("c", "config.yaml", "配置文件路径")
	host := flag.String("host", "", "监听地址（覆盖配置文件）")
	port := flag.Int("p", 0, "监听端口（覆盖配置文件）")
	flag.Parse()

	// 加载配置
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	// 命令行参数覆盖
	if *host != "" {
		cfg.Server.Host = *host
	}
	if *port != 0 {
		cfg.Server.Port = *port
	}

	if len(cfg.Models) == 0 {
		log.Fatal("配置中没有定义任何模型，请检查 config.yaml")
	}

	fmt.Println()
	fmt.Println("╔══════════════════════════════════════╗")
	fmt.Println("║           clai  v1.0.0              ║")
	fmt.Println("║   CLI → OpenAI Protocol Gateway      ║")
	fmt.Println("╚══════════════════════════════════════╝")
	fmt.Println()

	srv := server.New(cfg)
	if err := srv.Run(); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
}
