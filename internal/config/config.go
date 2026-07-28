package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config 应用配置
type Config struct {
	OpenAIKey          string
	OpenAIBaseURL      string
	ModelName          string
	ServerPort         string
	DBPath             string
	LogLevel           string
	CORSAllowedOrigins []string
}

// Load 从 .env 文件 + 环境变量加载配置
// 优先级：.env 文件 > 系统环境变量 > 默认值
// （项目级配置应覆盖全局环境变量，避免系统环境变量干扰）
func Load() *Config {
	// Overload 会覆盖已存在的环境变量，确保 .env 文件优先
	_ = godotenv.Overload()

	cfg := &Config{
		OpenAIKey:     getEnv("OPENAI_API_KEY", ""),
		OpenAIBaseURL: getEnv("OPENAI_BASE_URL", ""),
		ModelName:     getEnv("MODEL_NAME", "gpt-4o-mini"),
		ServerPort:    getEnv("SERVER_PORT", "8080"),
		DBPath:        getEnv("DB_PATH", "./data/agent.db"),
		LogLevel:      getEnv("LOG_LEVEL", "info"),
	}
	origins := getEnv("CORS_ALLOWED_ORIGINS", "")
	if origins == "" {
		origins = fmt.Sprintf("http://localhost:%s,http://127.0.0.1:%s", cfg.ServerPort, cfg.ServerPort)
	}
	for _, origin := range strings.Split(origins, ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			cfg.CORSAllowedOrigins = append(cfg.CORSAllowedOrigins, trimmed)
		}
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
