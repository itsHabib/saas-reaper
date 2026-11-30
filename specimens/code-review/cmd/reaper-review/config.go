package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type config struct {
	listenAddr    string
	databasePath  string
	webhookSecret string
	adminToken    string
	readToken     string
	adminActor    string
	githubBaseURL string
	githubToken   string
	enableStudio  bool
	webhookSync   bool
	passDelay     time.Duration
	llmBaseURL    string
	llmAPIKey     string
	llmModel      string
}

func loadConfig() (config, error) {
	cfg := config{
		listenAddr:    envOrDefault("REAPER_LISTEN_ADDR", "127.0.0.1:19610"),
		databasePath:  envOrDefault("REAPER_DB_PATH", "./data/reaper-review.db"),
		webhookSecret: strings.TrimSpace(os.Getenv("REAPER_WEBHOOK_SECRET")),
		adminToken:    strings.TrimSpace(os.Getenv("REAPER_ADMIN_TOKEN")),
		readToken:     strings.TrimSpace(os.Getenv("REAPER_READ_TOKEN")),
		adminActor:    envOrDefault("REAPER_ADMIN_ACTOR", "admin"),
		githubBaseURL: strings.TrimSpace(os.Getenv("REAPER_GITHUB_BASE_URL")),
		githubToken:   strings.TrimSpace(os.Getenv("REAPER_GITHUB_TOKEN")),
		enableStudio:  os.Getenv("REAPER_ENABLE_STUDIO") == "1",
		webhookSync:   os.Getenv("REAPER_WEBHOOK_SYNC") == "1",
		llmBaseURL:    strings.TrimSpace(os.Getenv("REAPER_LLM_BASE_URL")),
		llmAPIKey:     strings.TrimSpace(os.Getenv("REAPER_LLM_API_KEY")),
		llmModel:      strings.TrimSpace(os.Getenv("REAPER_LLM_MODEL")),
	}
	if cfg.webhookSecret == "" || cfg.adminToken == "" || cfg.readToken == "" {
		return config{}, errors.New("REAPER_WEBHOOK_SECRET, REAPER_ADMIN_TOKEN, and REAPER_READ_TOKEN must be set")
	}
	if delayRaw := strings.TrimSpace(os.Getenv("REAPER_PASS_DELAY_MS")); delayRaw != "" {
		ms, err := strconv.Atoi(delayRaw)
		if err != nil || ms < 0 {
			return config{}, fmt.Errorf("invalid REAPER_PASS_DELAY_MS %q", delayRaw)
		}
		cfg.passDelay = time.Duration(ms) * time.Millisecond
	}
	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	return val
}
