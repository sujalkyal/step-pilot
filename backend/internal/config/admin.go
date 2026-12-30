package config

import (
	"errors"
	"net/url"
	"os"
)

// AdminConfig is exclusively for offline administrative commands.
// It must never be used by the running HTTP server.
type AdminConfig struct {
	AppEnv      string
	DatabaseURL string
}

func LoadAdmin() (AdminConfig, error) {
	return loadAdmin(os.Getenv)
}

func loadAdmin(getenv func(string) string) (
	AdminConfig,
	error,
) {
	cfg := AdminConfig{
		AppEnv:      getenv("APP_ENV"),
		DatabaseURL: getenv("ADMIN_DATABASE_URL"),
	}

	if err := validateDatabaseConnection(
		cfg.AppEnv,
		cfg.DatabaseURL,
		"ADMIN_DATABASE_URL",
		"postgres",
	); err != nil {
		return AdminConfig{}, err
	}

	dsn, err := url.Parse(cfg.DatabaseURL)
	if err != nil {
		return AdminConfig{}, errors.New(
			"invalid administrator configuration",
		)
	}

	if dsn.User.Username() == "steppilot_app" {
		return AdminConfig{}, errors.New(
			"administrative commands require a schema-owner connection",
		)
	}

	return cfg, nil
}
