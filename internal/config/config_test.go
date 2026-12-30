package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func clearConfigEnvs(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"PORT",
		"APP_DB_PATH",
		"APP_DB_URL",
		"APP_DB_AUTH_TOKEN",
		"APP_SECURE_COOKIE",
		"APP_TRUST_PROXY",
		"APP_LOG_LEVEL",
	} {
		t.Setenv(k, "")
	}
}

func TestLoad_Defaults(t *testing.T) {
	clearConfigEnvs(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() lỗi không mong muốn = %v", err)
	}

	if cfg.Port != DefaultPort {
		t.Errorf("Port = %q; mong muốn %q", cfg.Port, DefaultPort)
	}
	if cfg.Addr() != ":8080" {
		t.Errorf("Addr() = %q; mong muốn %q", cfg.Addr(), ":8080")
	}
	if cfg.DBPath != DefaultDBPath {
		t.Errorf("DBPath = %q; mong muốn %q", cfg.DBPath, DefaultDBPath)
	}
	if cfg.DBURL != "" || cfg.DBAuthToken != "" {
		t.Errorf("DBURL/DBAuthToken mặc định phải rỗng, nhận (%q, %q)", cfg.DBURL, cfg.DBAuthToken)
	}
	if cfg.UseRemoteDB() {
		t.Errorf("UseRemoteDB() = true; mong muốn false khi không có APP_DB_URL")
	}
	if cfg.SecureCookie {
		t.Errorf("SecureCookie = true; mong muốn false")
	}
	if cfg.TrustProxy {
		t.Errorf("TrustProxy = true; mong muốn false")
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v; mong muốn %v", cfg.LogLevel, slog.LevelInfo)
	}
}

func TestLoad_Overrides(t *testing.T) {
	clearConfigEnvs(t)

	t.Setenv("PORT", " 9090 ")
	t.Setenv("APP_DB_PATH", " /data/app.db ")
	t.Setenv("APP_DB_URL", " libsql://todo-demo.turso.io ")
	t.Setenv("APP_DB_AUTH_TOKEN", " super-secret-token ")
	t.Setenv("APP_SECURE_COOKIE", "true")
	t.Setenv("APP_TRUST_PROXY", "1")
	t.Setenv("APP_LOG_LEVEL", "DEBUG")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() lỗi không mong muốn = %v", err)
	}

	if cfg.Port != "9090" || cfg.Addr() != ":9090" {
		t.Errorf("Port/Addr = (%q, %q); mong muốn (\"9090\", \":9090\")", cfg.Port, cfg.Addr())
	}
	if cfg.DBPath != "/data/app.db" {
		t.Errorf("DBPath = %q; mong muốn %q", cfg.DBPath, "/data/app.db")
	}
	if cfg.DBURL != "libsql://todo-demo.turso.io" {
		t.Errorf("DBURL = %q; mong muốn %q", cfg.DBURL, "libsql://todo-demo.turso.io")
	}
	if cfg.DBAuthToken != "super-secret-token" {
		t.Errorf("DBAuthToken = %q; mong muốn %q", cfg.DBAuthToken, "super-secret-token")
	}
	if !cfg.UseRemoteDB() {
		t.Errorf("UseRemoteDB() = false; mong muốn true")
	}
	if !cfg.SecureCookie {
		t.Errorf("SecureCookie = false; mong muốn true")
	}
	if !cfg.TrustProxy {
		t.Errorf("TrustProxy = false; mong muốn true")
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v; mong muốn %v", cfg.LogLevel, slog.LevelDebug)
	}
}

func TestLoad_LogLevels(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want slog.Level
	}{
		{name: "debug", raw: "debug", want: slog.LevelDebug},
		{name: "info", raw: "info", want: slog.LevelInfo},
		{name: "warn", raw: "warn", want: slog.LevelWarn},
		{name: "warning", raw: "WARNING", want: slog.LevelWarn},
		{name: "error", raw: "error", want: slog.LevelError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnvs(t)
			t.Setenv("APP_LOG_LEVEL", tc.raw)

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() lỗi = %v", err)
			}
			if cfg.LogLevel != tc.want {
				t.Errorf("LogLevel = %v; mong muốn %v", cfg.LogLevel, tc.want)
			}
		})
	}
}

func TestLoad_InvalidEnvs(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "PORT không phải số", key: "PORT", value: "abc"},
		{name: "PORT bằng 0", key: "PORT", value: "0"},
		{name: "PORT âm", key: "PORT", value: "-1"},
		{name: "PORT vượt 65535", key: "PORT", value: "70000"},
		{name: "APP_SECURE_COOKIE sai định dạng", key: "APP_SECURE_COOKIE", value: "yes-please"},
		{name: "APP_TRUST_PROXY sai định dạng", key: "APP_TRUST_PROXY", value: "maybe"},
		{name: "APP_LOG_LEVEL không hợp lệ", key: "APP_LOG_LEVEL", value: "trace"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnvs(t)
			t.Setenv(tc.key, tc.value)

			if _, err := Load(); err == nil {
				t.Errorf("Load() với %s=%q phải trả lỗi nhưng lại nil", tc.key, tc.value)
			}
		})
	}
}

func TestNewLogger_RedactsSecretsAndConfig(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo)

	cfg := Config{
		Port:         "8080",
		DBPath:       "./tasks.db",
		DBURL:        "libsql://my-db.turso.io?authToken=inline-secret",
		DBAuthToken:  "eyJhbGciOi-very-secret-token",
		SecureCookie: true,
		TrustProxy:   true,
		LogLevel:     slog.LevelInfo,
	}

	logger.Info("khởi động server",
		"config", cfg,
		"password", "MyP@ssw0rd123",
		"session_token", "raw-session-xyz",
		"api_secret", "top-secret-val",
		"cookie", "sid=raw-cookie-val",
		"user", "khoa",
	)

	out := buf.String()
	for _, secret := range []string{
		"eyJhbGciOi-very-secret-token",
		"inline-secret",
		"MyP@ssw0rd123",
		"raw-session-xyz",
		"top-secret-val",
		"raw-cookie-val",
	} {
		if strings.Contains(out, secret) {
			t.Errorf("log bị rò rỉ thông tin nhạy cảm %q trong output: %s", secret, out)
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("log không phải JSON hợp lệ: %v; output = %s", err, out)
	}
	if parsed["user"] != "khoa" {
		t.Errorf("trường thường user bị mất hoặc sai: %v", parsed["user"])
	}
	if parsed["password"] != "[REDACTED]" {
		t.Errorf("password = %v; mong muốn [REDACTED]", parsed["password"])
	}
	if parsed["session_token"] != "[REDACTED]" {
		t.Errorf("session_token = %v; mong muốn [REDACTED]", parsed["session_token"])
	}
	if parsed["cookie"] != "[REDACTED]" {
		t.Errorf("cookie = %v; mong muốn [REDACTED]", parsed["cookie"])
	}
	cfgMap, ok := parsed["config"].(map[string]any)
	if !ok || cfgMap["secure_cookie"] != true {
		t.Errorf("config.secure_cookie phải giữ nguyên giá trị bool true, nhận: %v", parsed["config"])
	}
}

func TestConfig_LogValue_LocalMode(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo)

	cfg := Config{
		Port:     DefaultPort,
		DBPath:   DefaultDBPath,
		LogLevel: slog.LevelInfo,
	}
	logger.Info("local", "config", cfg)

	out := buf.String()
	if !strings.Contains(out, `"db_mode":"local_sqlite"`) {
		t.Errorf("mong muốn db_mode=local_sqlite trong log: %s", out)
	}
	if !strings.Contains(out, `"db_auth_token":"[REDACTED]"`) {
		t.Errorf("ReplaceAttr phải che db_auth_token trong log: %s", out)
	}
}

func TestNewLogger_NilWriterDefaultsToStdout(t *testing.T) {
	logger := NewLogger(nil, slog.LevelError)
	if logger == nil {
		t.Fatal("NewLogger(nil, ...) trả về nil")
	}
}
