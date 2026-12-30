package config

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
)

const (
	DefaultPort   = "8080"
	DefaultDBPath = "./tasks.db"
)

// Config lưu toàn bộ cấu hình ứng dụng đọc từ biến môi trường (12-Factor App).
type Config struct {
	Port         string
	DBPath       string
	DBURL        string
	DBAuthToken  string
	SecureCookie bool
	TrustProxy   bool
	LogLevel     slog.Level
}

// Load đọc cấu hình từ biến môi trường với giá trị mặc định an toàn cho môi trường dev cục bộ.
func Load() (Config, error) {
	cfg := Config{
		Port:     DefaultPort,
		DBPath:   DefaultDBPath,
		LogLevel: slog.LevelInfo,
	}

	if v := strings.TrimSpace(os.Getenv("PORT")); v != "" {
		portNum, err := strconv.Atoi(v)
		if err != nil || portNum < 1 || portNum > 65535 {
			return Config{}, fmt.Errorf("biến môi trường PORT=%q không hợp lệ (cần số nguyên từ 1 đến 65535)", v)
		}
		cfg.Port = strconv.Itoa(portNum)
	}

	if v := strings.TrimSpace(os.Getenv("APP_DB_PATH")); v != "" {
		cfg.DBPath = v
	}

	cfg.DBURL = strings.TrimSpace(os.Getenv("APP_DB_URL"))
	cfg.DBAuthToken = strings.TrimSpace(os.Getenv("APP_DB_AUTH_TOKEN"))

	secureCookie, err := parseBoolEnv("APP_SECURE_COOKIE", false)
	if err != nil {
		return Config{}, err
	}
	cfg.SecureCookie = secureCookie

	trustProxy, err := parseBoolEnv("APP_TRUST_PROXY", false)
	if err != nil {
		return Config{}, err
	}
	cfg.TrustProxy = trustProxy

	level, err := parseLogLevelEnv("APP_LOG_LEVEL", slog.LevelInfo)
	if err != nil {
		return Config{}, err
	}
	cfg.LogLevel = level

	return cfg, nil
}

// Addr trả về địa chỉ lắng nghe cho http.Server (ví dụ ":8080").
func (c Config) Addr() string {
	return ":" + c.Port
}

// UseRemoteDB trả về true khi ứng dụng được cấu hình kết nối tới Turso qua APP_DB_URL.
func (c Config) UseRemoteDB() bool {
	return c.DBURL != ""
}

// LogValue triển khai slog.LogValuer để ẩn thông tin nhạy cảm khi ghi log Config.
func (c Config) LogValue() slog.Value {
	dbMode := "local_sqlite"
	if c.UseRemoteDB() {
		dbMode = "remote_turso"
	}

	tokenStatus := "(empty)"
	if c.DBAuthToken != "" {
		tokenStatus = "[REDACTED]"
	}

	return slog.GroupValue(
		slog.String("port", c.Port),
		slog.String("db_mode", dbMode),
		slog.String("db_path", c.DBPath),
		slog.Bool("has_db_url", c.DBURL != ""),
		slog.String("db_auth_token", tokenStatus),
		slog.Bool("secure_cookie", c.SecureCookie),
		slog.Bool("trust_proxy", c.TrustProxy),
		slog.String("log_level", c.LogLevel.String()),
	)
}

// NewLogger tạo logger cấu trúc JSON dùng log/slog và tự động ẩn các trường nhạy cảm.
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stdout
	}
	opts := &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if isSensitiveKey(a.Key) {
				return slog.String(a.Key, "[REDACTED]")
			}
			return a
		},
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	if k == "secure_cookie" {
		return false
	}
	for _, needle := range []string{"password", "token", "secret", "cookie", "authorization"} {
		if strings.Contains(k, needle) {
			return true
		}
	}
	return false
}

func parseBoolEnv(name string, defaultVal bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultVal, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("biến môi trường %s=%q không hợp lệ (cần true/false): %w", name, raw, err)
	}
	return v, nil
}

func parseLogLevelEnv(name string, defaultVal slog.Level) (slog.Level, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultVal, nil
	}
	switch strings.ToLower(raw) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return defaultVal, fmt.Errorf("biến môi trường %s=%q không hợp lệ (chỉ chấp nhận debug, info, warn, error)", name, raw)
	}
}
