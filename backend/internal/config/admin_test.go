package config

import "testing"

func TestLoadAdminConfiguration(t *testing.T) {
	env := map[string]string{
		"APP_ENV": "local",
		"ADMIN_DATABASE_URL": "postgres://postgres@" +
			"127.0.0.1:5433/steppilot?sslmode=disable",
	}

	cfg, err := loadAdmin(func(key string) string {
		return env[key]
	})

	if err != nil {
		t.Fatal(err)
	}

	if cfg.AppEnv != "local" {
		t.Fatal("unexpected environment")
	}
}

func TestRejectUnsafeAdminConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		appEnv string
		dsn    string
	}{
		{
			name:   "missing administrator URL",
			appEnv: "local",
		},
		{
			name:   "runtime role",
			appEnv: "local",
			dsn: "postgres://steppilot_app@" +
				"127.0.0.1:5433/steppilot?sslmode=disable",
		},
		{
			name:   "test database not allowed by operational CLI",
			appEnv: "local",
			dsn: "postgres://postgres@" +
				"127.0.0.1:5433/steppilot_test?sslmode=disable",
		},
		{
			name:   "nonlocal administrator connection",
			appEnv: "local",
			dsn: "postgres://postgres@" +
				"example.com:5433/steppilot?sslmode=disable",
		},
		{
			name:   "unverified hosted TLS",
			appEnv: "hosted",
			dsn: "postgres://postgres@" +
				"example.com:5432/postgres?sslmode=require",
		},
		{
			name:   "unsupported database connection option",
			appEnv: "local",
			dsn: "postgres://postgres@" +
				"127.0.0.1:5433/steppilot?sslmode=disable&user=other",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadAdmin(func(key string) string {
				switch key {
				case "APP_ENV":
					return tt.appEnv
				case "ADMIN_DATABASE_URL":
					return tt.dsn
				default:
					return ""
				}
			})

			if err == nil {
				t.Fatal("unsafe configuration was accepted")
			}
		})
	}
}

func TestHostedAdminConfiguration(t *testing.T) {
	env := map[string]string{
		"APP_ENV": "hosted",
		"ADMIN_DATABASE_URL": "postgres://postgres@" +
			"example.com:5432/postgres?sslmode=verify-full",
	}

	_, err := loadAdmin(func(key string) string {
		return env[key]
	})

	if err != nil {
		t.Fatal(err)
	}
}
