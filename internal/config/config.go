package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr      string
	GRPCAddr      string
	DatabaseURL   string
	KafkaTopic    string
	KafkaDLQTopic string
	LogLevel      string
	KafkaBrokers  []string
	ShutdownTTL   time.Duration
	FailInject    bool
}

// LoadDotEnv sets unset keys from a local .env file. Existing environment values win.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, strings.TrimSpace(value))
	}
	return sc.Err()
}

func Load() (Config, error) {
	cfg := Config{
		// Bind to loopback by default so demos hit 127.0.0.1, not [::1].
		HTTPAddr:      env("HTTP_ADDR", "127.0.0.1:8080"),
		GRPCAddr:      env("GRPC_ADDR", "127.0.0.1:9090"),
		DatabaseURL:   strings.TrimSpace(os.Getenv("DATABASE_URL")),
		KafkaBrokers:  splitCSV(env("KAFKA_BROKERS", "localhost:19092")),
		KafkaTopic:    strings.TrimSpace(env("KAFKA_TOPIC", "player.events")),
		KafkaDLQTopic: strings.TrimSpace(env("KAFKA_DLQ_TOPIC", "player.events.dlq")),
		LogLevel:      env("LOG_LEVEL", "info"),
		ShutdownTTL:   10 * time.Second,
		FailInject:    envOn("FAIL_INJECT"),
	}
	if cfg.DatabaseURL == "" {
		cfg.DatabaseURL = "postgres://engagepulse:engagepulse@localhost:5432/engagepulse?sslmode=disable"
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return fmt.Errorf("HTTP_ADDR is required")
	}
	if strings.TrimSpace(c.GRPCAddr) == "" {
		return fmt.Errorf("GRPC_ADDR is required")
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if len(c.KafkaBrokers) == 0 {
		return fmt.Errorf("KAFKA_BROKERS is required")
	}
	if strings.TrimSpace(c.KafkaTopic) == "" {
		return fmt.Errorf("KAFKA_TOPIC is required")
	}
	if strings.TrimSpace(c.KafkaDLQTopic) == "" {
		return fmt.Errorf("KAFKA_DLQ_TOPIC is required")
	}
	return nil
}

func envOn(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		v = strings.TrimSpace(v)
		if v == "" {
			return ""
		}
		return v
	}
	return fallback
}

func splitCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
