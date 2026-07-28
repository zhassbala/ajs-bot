package config

import (
	"fmt"
	"os"
	"strings"
)

type Config struct {
	DatabaseURL      string
	TelegramBotToken string
	OllamaURL        string
	OllamaModel      string
	DataDir          string
}

func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:      getenv("DATABASE_URL", "postgres://cv:cv@localhost:5432/cv_extractor?sslmode=disable"),
		TelegramBotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		OllamaURL:        getenv("OLLAMA_URL", "http://localhost:11434/api/chat"),
		OllamaModel:      getenv("OLLAMA_MODEL", "qwen2.5:latest"),
		DataDir:          getenv("DATA_DIR", "data"),
	}
	if strings.TrimSpace(cfg.TelegramBotToken) == "" {
		return Config{}, fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	return cfg, nil
}

// LoadWorker loads config for the worker process (bot token needed for notify).
func LoadWorker() (Config, error) {
	return Load()
}

// LoadAdmin loads DB-only config for the admin CLI (no Telegram token required).
func LoadAdmin() (Config, error) {
	cfg := Config{
		DatabaseURL: getenv("DATABASE_URL", "postgres://cv:cv@localhost:5432/cv_extractor?sslmode=disable"),
		DataDir:     getenv("DATA_DIR", "data"),
	}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
