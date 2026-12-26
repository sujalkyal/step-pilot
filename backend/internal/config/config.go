package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	AppEnv       string
	HTTPAddr     string
	PublicOrigin string
	DatabaseURL  string
	DBMaxConns   int32
}

func Load() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		AppEnv:       getenv("APP_ENV"),
		HTTPAddr:     getenv("HTTP_ADDR"),
		PublicOrigin: getenv("PUBLIC_ORIGIN"),
		DatabaseURL:  getenv("DATABASE_URL"),
	}

	if cfg.AppEnv != "local" && cfg.AppEnv != "hosted" {
		return Config{}, errors.New(
			"APP_ENV must be local or hosted",
		)
	}

	host, port, err := net.SplitHostPort(cfg.HTTPAddr)
	if err != nil || !validPort(port) {
		return Config{}, errors.New(
			"HTTP_ADDR must contain a valid host and port",
		)
	}

	if cfg.AppEnv == "local" && host != "127.0.0.1" {
		return Config{}, errors.New(
			"local HTTP_ADDR must bind to 127.0.0.1",
		)
	}

	if err := validateOrigin(cfg); err != nil {
		return Config{}, err
	}

	if err := validateDatabaseURL(cfg); err != nil {
		return Config{}, err
	}

	maxConns, err := strconv.ParseInt(
		getenv("DB_MAX_CONNS"),
		10,
		32,
	)

	if err != nil || maxConns < 1 || maxConns > 50 {
		return Config{}, errors.New(
			"DB_MAX_CONNS must be an integer between 1 and 50",
		)
	}

	cfg.DBMaxConns = int32(maxConns)

	return cfg, nil
}

func validateOrigin(cfg Config) error {
	origin, err := url.Parse(cfg.PublicOrigin)

	if err != nil ||
		origin.Hostname() == "" ||
		origin.User != nil ||
		origin.Path != "" ||
		origin.RawQuery != "" ||
		origin.ForceQuery ||
		strings.Contains(cfg.PublicOrigin, "#") {
		return errors.New(
			"PUBLIC_ORIGIN must be a valid origin without a path, credentials, query or fragment",
		)
	}

	if origin.Port() != "" && !validPort(origin.Port()) {
		return errors.New("PUBLIC_ORIGIN has an invalid port")
	}

	switch cfg.AppEnv {
	case "local":
		if cfg.PublicOrigin != "http://"+cfg.HTTPAddr {
			return errors.New(
				"local PUBLIC_ORIGIN must exactly match the HTTP server address",
			)
		}

	case "hosted":
		if origin.Scheme != "https" {
			return errors.New(
				"hosted PUBLIC_ORIGIN must use HTTPS",
			)
		}
	}

	return nil
}

func validateDatabaseURL(cfg Config) error {
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	dsn, err := url.Parse(cfg.DatabaseURL)

	if err != nil ||
		(dsn.Scheme != "postgres" &&
			dsn.Scheme != "postgresql") ||
		dsn.Hostname() == "" ||
		strings.Contains(dsn.Host, ",") ||
		!validPort(dsn.Port()) ||
		dsn.User == nil ||
		dsn.User.Username() == "" ||
		len(dsn.Path) <= 1 ||
		strings.Contains(dsn.Path[1:], "/") ||
		dsn.Fragment != "" {
		return errors.New(
			"DATABASE_URL must be a valid PostgreSQL connection URL",
		)
	}

	options, err := url.ParseQuery(dsn.RawQuery)
	if err != nil {
		return errors.New(
			"DATABASE_URL contains invalid connection options",
		)
	}

	// Only connection options that are currently needed
	// are accepted.
	for key, values := range options {
		if key != "sslmode" && key != "sslrootcert" {
			return errors.New(
				"DATABASE_URL contains an unsupported connection option",
			)
		}

		if len(values) != 1 || values[0] == "" {
			return errors.New(
				"DATABASE_URL contains an invalid connection option",
			)
		}
	}

	sslMode := options.Get("sslmode")

	switch cfg.AppEnv {
	case "local":
		if dsn.Hostname() != "127.0.0.1" {
			return errors.New(
				"local DATABASE_URL must use the loopback address",
			)
		}

		if dsn.User.Username() != "steppilot_app" {
			return errors.New(
				"local DATABASE_URL must use steppilot_app",
			)
		}

		if dsn.Path != "/steppilot" {
			return errors.New(
				"local DATABASE_URL must target the steppilot database",
			)
		}

		if sslMode != "disable" {
			return errors.New(
				"local DATABASE_URL must explicitly use sslmode=disable",
			)
		}

	case "hosted":
		if sslMode != "verify-full" {
			return errors.New(
				"hosted DATABASE_URL must use sslmode=verify-full",
			)
		}
	}

	return nil
}

func validPort(value string) bool {
	port, err := strconv.Atoi(value)
	return err == nil && port >= 1 && port <= 65535
}
