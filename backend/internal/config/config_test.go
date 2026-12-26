package config

import "testing"

func validEnvironment() map[string]string {
	return map[string]string{
		"APP_ENV":       "local",
		"HTTP_ADDR":     "127.0.0.1:8080",
		"PUBLIC_ORIGIN": "http://127.0.0.1:8080",
		"DATABASE_URL": "postgres://steppilot_app@" +
			"127.0.0.1:5433/steppilot?sslmode=disable",
		"DB_MAX_CONNS": "5",
	}
}

func TestLoadValidConfiguration(t *testing.T) {
	env := validEnvironment()

	cfg, err := load(func(key string) string {
		return env[key]
	})

	if err != nil {
		t.Fatalf("expected valid configuration: %v", err)
	}

	if cfg.AppEnv != "local" {
		t.Errorf("unexpected application environment")
	}

	if cfg.HTTPAddr != "127.0.0.1:8080" {
		t.Errorf("unexpected HTTP address")
	}

	if cfg.DBMaxConns != 5 {
		t.Errorf("expected 5 connections, got %d", cfg.DBMaxConns)
	}
}

func TestLoadInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{
			name:  "missing database URL",
			key:   "DATABASE_URL",
			value: "",
		},
		{
			name:  "invalid environment",
			key:   "APP_ENV",
			value: "development",
		},
		{
			name:  "invalid HTTP port",
			key:   "HTTP_ADDR",
			value: "127.0.0.1:99999",
		},
		{
			name:  "unsafe local HTTP binding",
			key:   "HTTP_ADDR",
			value: "0.0.0.0:8080",
		},
		{
			name:  "mismatched browser origin",
			key:   "PUBLIC_ORIGIN",
			value: "http://localhost:8080",
		},
		{
			name:  "origin contains path",
			key:   "PUBLIC_ORIGIN",
			value: "http://127.0.0.1:8080/dashboard",
		},
		{
			name:  "zero connection limit",
			key:   "DB_MAX_CONNS",
			value: "0",
		},
		{
			name:  "invalid connection limit",
			key:   "DB_MAX_CONNS",
			value: "abc",
		},
		{
			name: "administrator connection rejected",
			key:  "DATABASE_URL",
			value: "postgres://postgres@" +
				"127.0.0.1:5433/steppilot?sslmode=disable",
		},
		{
			name: "incorrect database",
			key:  "DATABASE_URL",
			value: "postgres://steppilot_app@" +
				"127.0.0.1:5433/other?sslmode=disable",
		},
		{
			name: "remote database without TLS",
			key:  "DATABASE_URL",
			value: "postgres://steppilot_app@" +
				"example.com:5432/steppilot?sslmode=disable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnvironment()
			env[tt.key] = tt.value

			_, err := load(func(key string) string {
				return env[key]
			})

			if err == nil {
				t.Fatal("expected configuration validation error")
			}
		})
	}
}

func TestHostedConfigurationRequiresVerifiedTLS(t *testing.T) {
	env := validEnvironment()
	env["APP_ENV"] = "hosted"
	env["HTTP_ADDR"] = ":8080"
	env["PUBLIC_ORIGIN"] = "https://steppilot.example.com"
	env["DATABASE_URL"] = "postgres://steppilot_app@" +
		"db.example.com:5432/postgres?sslmode=require"

	_, err := load(func(key string) string {
		return env[key]
	})

	if err == nil {
		t.Fatal("expected unverified hosted TLS to be rejected")
	}

	env["DATABASE_URL"] = "postgres://steppilot_app@" +
		"db.example.com:5432/postgres?sslmode=verify-full"

	_, err = load(func(key string) string {
		return env[key]
	})

	if err != nil {
		t.Fatalf("expected valid hosted configuration: %v", err)
	}
}
