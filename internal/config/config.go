package config

import (
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"

	"labtrace/internal/appconst"

	"github.com/joho/godotenv"
)

type Config struct {
	AliAccessKeyID  string
	AliAccessSecret string
	// Host is the listen address. It defaults to loopback only: the API has
	// no login system, so binding all interfaces would expose all medical
	// data to the LAN. Set HOST explicitly to change this.
	Host            string
	Port            string
	UploadDir       string
	BackupDir       string
	DBPath          string
	OCRQuotaMonthly int
	DevMode         bool // 开发模式，设为 true 时返回详细错误信息
}

// IsLoopback reports whether Host binds only the loopback interface.
func (c *Config) IsLoopback() bool {
	if strings.EqualFold(c.Host, "localhost") {
		return true
	}
	ip := net.ParseIP(c.Host)
	return ip != nil && ip.IsLoopback()
}

var (
	cachedConfig *Config
	configOnce   sync.Once
	configErr    error
)

// Load 加载配置并缓存。每次返回一份副本，调用方修改返回值不会污染缓存。
func Load() (*Config, error) {
	configOnce.Do(func() {
		cachedConfig, configErr = loadInternal()
	})
	if configErr != nil {
		return nil, configErr
	}
	cp := *cachedConfig
	return &cp, nil
}

func loadInternal() (*Config, error) {
	// .env is optional; env vars take precedence
	_ = godotenv.Load()

	cfg := &Config{
		Host:      getEnv("HOST", "127.0.0.1"),
		Port:      getEnv("PORT", "8080"),
		UploadDir: getEnv("UPLOAD_DIR", "data/uploads"),
		BackupDir: getEnv("BACKUP_DIR", "data/backups"),
		DBPath:    getEnv("DB_PATH", "data/labtrace.db"),
	}

	// OCR credentials
	cfg.AliAccessKeyID = os.Getenv("ALI_ACCESS_KEY_ID")
	cfg.AliAccessSecret = os.Getenv("ALI_ACCESS_KEY_SECRET")

	// OCR monthly quota: an explicitly set but invalid value is a config
	// error, not something to silently replace with the default.
	cfg.OCRQuotaMonthly = appconst.OCRQuotaDefault
	if v := os.Getenv("OCR_QUOTA_MONTHLY"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("OCR_QUOTA_MONTHLY must be a positive integer, got %q", v)
		}
		cfg.OCRQuotaMonthly = n
	}

	// Dev mode
	if v := os.Getenv("DEV_MODE"); v == "true" {
		cfg.DevMode = true
		log.Printf("[config] 警告: DEV_MODE=true，接口将返回详细内部错误信息，请勿在不可信网络环境使用")
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	port, err := strconv.Atoi(c.Port)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("PORT must be an integer in 1..65535, got %q", c.Port)
	}
	if c.Host == "" {
		return fmt.Errorf("HOST must not be empty (use 127.0.0.1 for loopback only)")
	}
	if !strings.EqualFold(c.Host, "localhost") && net.ParseIP(c.Host) == nil {
		return fmt.Errorf("HOST must be an IP address or localhost, got %q", c.Host)
	}
	for name, p := range map[string]string{
		"UPLOAD_DIR": c.UploadDir,
		"BACKUP_DIR": c.BackupDir,
		"DB_PATH":    c.DBPath,
	} {
		if strings.TrimSpace(p) == "" || strings.ContainsRune(p, '\x00') {
			return fmt.Errorf("%s must be a non-empty path", name)
		}
	}
	return nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// SanitizeError returns a safe error message based on DevMode.
// In production (DevMode=false) internal error details are hidden;
// in DevMode the raw error is returned for debugging.
func SanitizeError(err error) string {
	if err == nil {
		return ""
	}
	cfg, cfgErr := Load()
	if cfgErr != nil || !cfg.DevMode {
		return "内部服务器错误"
	}
	return err.Error()
}
