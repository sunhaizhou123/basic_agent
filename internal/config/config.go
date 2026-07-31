package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"basic_agent/internal/ctxmgr"
	"basic_agent/internal/memory"

	"github.com/joho/godotenv"
)

// Config 应用配置
type Config struct {
	OpenAIKey          string
	OpenAIBaseURL      string
	ModelName          string
	ServerPort         string
	DBPath             string
	TokenizerPath      string
	LogLevel           string
	CORSAllowedOrigins []string
	SkillsDir          string
	Context            ctxmgr.ContextConfig
	Memory             memory.Config
}

// Load 从 .env 文件 + 环境变量加载配置
// 优先级：.env 文件 > 系统环境变量 > 默认值
// （项目级配置应覆盖全局环境变量，避免系统环境变量干扰）
func Load() *Config {
	cfg, err := LoadWithError()
	if err != nil {
		fmt.Printf("警告: 上下文配置无效，使用默认值: %v\n", err)
		cfg = loadBaseConfig(ctxmgr.DefaultContextConfig(), memory.DefaultConfig())
	}
	return cfg
}

// LoadWithError loads and validates the complete configuration. Production
// startup uses this function so malformed context budgets fail fast.
func LoadWithError() (*Config, error) {
	// Overload 会覆盖已存在的环境变量，确保 .env 文件优先
	_ = godotenv.Overload()
	contextConfig := ctxmgr.DefaultContextConfig()
	var err error
	if contextConfig.Enabled, err = getEnvBool("CONTEXT_ENABLED", contextConfig.Enabled); err != nil {
		return nil, err
	}
	if contextConfig.MaxContextTokens, err = getEnvInt("MODEL_CONTEXT_WINDOW", contextConfig.MaxContextTokens); err != nil {
		return nil, err
	}
	contextConfig.TrimMode = ctxmgr.TrimMode(getEnv("CONTEXT_TRIM_MODE", string(contextConfig.TrimMode)))
	if contextConfig.MaxMessages, err = getEnvInt("CONTEXT_MAX_MESSAGES", contextConfig.MaxMessages); err != nil {
		return nil, err
	}
	if contextConfig.Summary.Enabled, err = getEnvBool("CONTEXT_SUMMARY_ENABLED", contextConfig.Summary.Enabled); err != nil {
		return nil, err
	}
	if contextConfig.Summary.TriggerRatio, err = getEnvFloat("CONTEXT_SUMMARY_TRIGGER_RATIO", contextConfig.Summary.TriggerRatio); err != nil {
		return nil, err
	}
	if contextConfig.Summary.KeepRecentRatio, err = getEnvFloat("CONTEXT_SUMMARY_KEEP_RECENT_RATIO", contextConfig.Summary.KeepRecentRatio); err != nil {
		return nil, err
	}
	if contextConfig.Summary.TargetRatio, err = getEnvFloat("CONTEXT_SUMMARY_TARGET_RATIO", contextConfig.Summary.TargetRatio); err != nil {
		return nil, err
	}
	if contextConfig.Summary.MaxInputTokens, err = getEnvInt("CONTEXT_SUMMARY_MAX_INPUT_TOKENS", contextConfig.Summary.MaxInputTokens); err != nil {
		return nil, err
	}
	if contextConfig.ToolResult.MaxTokens, err = getEnvInt("CONTEXT_TOOL_RESULT_MAX_TOKENS", contextConfig.ToolResult.MaxTokens); err != nil {
		return nil, err
	}
	contextConfig.TokenCounterMode = ctxmgr.TokenCounterMode(getEnv("CONTEXT_TOKEN_COUNTER_MODE", string(contextConfig.TokenCounterMode)))
	if err := contextConfig.Validate(); err != nil {
		return nil, fmt.Errorf("context configuration: %w", err)
	}

	memoryConfig, err := loadMemoryConfig()
	if err != nil {
		return nil, err
	}
	return loadBaseConfig(contextConfig, memoryConfig), nil
}

func loadBaseConfig(contextConfig ctxmgr.ContextConfig, memoryConfig memory.Config) *Config {

	cfg := &Config{
		OpenAIKey:     getEnv("OPENAI_API_KEY", ""),
		OpenAIBaseURL: getEnv("OPENAI_BASE_URL", ""),
		ModelName:     getEnv("MODEL_NAME", "gpt-4o-mini"),
		ServerPort:    getEnv("SERVER_PORT", "8080"),
		DBPath:        getEnv("DB_PATH", "./data/agent.db"),
		TokenizerPath: getEnv("TOKENIZER_PATH", "./data/tokenizer.json"),
		LogLevel:      getEnv("LOG_LEVEL", "info"),
		SkillsDir:     getEnv("SKILLS_DIR", ".claude/skills"),
		Context:       contextConfig,
		Memory:        memoryConfig,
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

func getEnvInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return value, nil
}

func getEnvFloat(key string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be a number: %w", key, err)
	}
	return value, nil
}

func getEnvBool(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean: %w", key, err)
	}
	return value, nil
}
