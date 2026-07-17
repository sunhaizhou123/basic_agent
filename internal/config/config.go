package config

import (
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

// Config 应用配置
type Config struct {
	OpenAIKey     string
	OpenAIBaseURL string
	ModelName     string
	ServerPort    string
}

// Load 从 .env 文件 + 环境变量加载配置
// 优先级：系统环境变量 > .env 文件 > 默认值
func Load() *Config {
	// 尝试加载 .env 文件（不存在不报错）
	_ = godotenv.Load()

	cfg := &Config{
		OpenAIKey:     getEnv("OPENAI_API_KEY", ""),
		OpenAIBaseURL: getEnv("OPENAI_BASE_URL", ""),
		ModelName:     getEnv("MODEL_NAME", "gpt-4o-mini"),
		ServerPort:    getEnv("SERVER_PORT", "8080"),
	}

	if cfg.OpenAIKey == "" {
		fmt.Println("警告: OPENAI_API_KEY 未设置，请在 .env 文件或环境变量中配置")
	}

	return cfg
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
