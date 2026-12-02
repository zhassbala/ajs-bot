package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL             string
	TelegramBotToken        string
	TelegramAllowedUsername string
	OpenAIKey               string
	OpenAIModel             string
	DataDir                 string
	PeriodicSearch          bool
	ShadowEvaluation        bool
}

var telegramUsernamePattern = regexp.MustCompile(`^[a-z0-9_]{5,32}$`)

func NormalizeTelegramUsername(raw string) string {
	name := strings.TrimSpace(raw)
	name = strings.TrimPrefix(name, "@")
	return strings.ToLower(name)
}

func Load() (Config, error) {
	cfg, err := LoadAdmin()
	if err != nil {
		return Config{}, err
	}
	cfg.TelegramBotToken = os.Getenv("TELEGRAM_BOT_TOKEN")
	if strings.TrimSpace(cfg.TelegramBotToken) == "" {
		return Config{}, fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}
	cfg.TelegramAllowedUsername = NormalizeTelegramUsername(os.Getenv("TELEGRAM_ALLOWED_USERNAME"))
	if cfg.TelegramAllowedUsername != "" && !telegramUsernamePattern.MatchString(cfg.TelegramAllowedUsername) {
		return Config{}, fmt.Errorf("TELEGRAM_ALLOWED_USERNAME must be 5-32 letters, digits, or underscores")
	}
	return cfg, nil
}

func LoadWorker() (Config, error) {
	cfg, err := Load()
	if err != nil {
		return Config{}, err
	}
	cfg.OpenAIKey, cfg.OpenAIModel = OpenAISettings()
	if cfg.OpenAIKey == "" {
		return Config{}, fmt.Errorf("OPENAI_API_KEY is required for the worker")
	}
	if cfg.TelegramAllowedUsername == "" {
		return Config{}, fmt.Errorf("TELEGRAM_ALLOWED_USERNAME is required for the worker")
	}
	cfg.PeriodicSearch, err = readFlag("PERIODIC_SEARCH_ENABLED")
	if err != nil {
		return Config{}, err
	}
	cfg.ShadowEvaluation, err = readFlag("SHADOW_EVALUATION_ENABLED")
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func OpenAISettings() (key, model string) {
	return strings.TrimSpace(os.Getenv("OPENAI_API_KEY")), strings.TrimSpace(os.Getenv("OPENAI_MODEL"))
}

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

func readFlag(key string) (bool, error) {
	enabled, err := strconv.ParseBool(getenv(key, "false"))
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", key)
	}
	return enabled, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
