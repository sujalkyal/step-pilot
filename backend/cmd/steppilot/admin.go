package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"github.com/sujalkyal/step-pilot/backend/internal/admin"
	"github.com/sujalkyal/step-pilot/backend/internal/config"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func openAdmin() (*pgxpool.Pool, error) {
	cfg, err := config.LoadAdmin()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	return postgres.OpenAdmin(ctx, cfg)
}

func initProject() error {
	pool, err := openAdmin()
	if err != nil {
		return err
	}
	defer pool.Close()

	ctx := context.Background()

	exists, err := admin.ProjectExists(ctx, pool)
	if err != nil {
		return err
	}

	if exists {
		fmt.Println(
			"StepPilot is already initialized; no changes made.",
		)

		return nil
	}

	// Run this offline command from the backend directory.
	definitionPath := filepath.Join(
		"..",
		"examples",
		"onboarding.json",
	)

	rawDefinition, err := os.ReadFile(definitionPath)
	if err != nil {
		return errors.New(
			"could not read onboarding example; run init from the backend directory",
		)
	}

	if len(rawDefinition) > 64*1024 {
		return errors.New(
			"onboarding definition exceeds the allowed size",
		)
	}

	if _, err := admin.ValidateDemo(rawDefinition); err != nil {
		return err
	}

	login, err := readLine("Owner login: ")
	if err != nil {
		return err
	}

	password, err := readSecret("Owner password: ")
	if err != nil {
		return err
	}
	defer clear(password)

	confirmed, err := readSecret("Confirm owner password: ")
	if err != nil {
		return err
	}
	defer clear(confirmed)

	if !bytes.Equal(password, confirmed) {
		return errors.New("passwords do not match")
	}

	result, err := admin.Initialize(
		ctx,
		pool,
		login,
		password,
		rawDefinition,
	)

	if errors.Is(err, admin.ErrAlreadyInitialized) {
		fmt.Println(
			"StepPilot is already initialized; no changes made.",
		)

		return nil
	}

	if err != nil {
		return err
	}

	fmt.Println("StepPilot initialized successfully.")
	fmt.Println("Project ID:", result.ProjectID)
	fmt.Println("Workflow ID:", result.WorkflowID)
	fmt.Println("Pinned version ID:", result.VersionID)

	return nil
}

func createAPIKey() error {
	// Avoid accidentally redirecting a newly issued secret
	// to a file or noninteractive process.
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New(
			"API key creation requires an interactive terminal",
		)
	}

	pool, err := openAdmin()
	if err != nil {
		return err
	}
	defer pool.Close()

	name, err := readLine("API key name: ")
	if err != nil {
		return err
	}

	key, err := admin.CreateKey(
		context.Background(),
		pool,
		name,
	)

	if err != nil {
		return err
	}

	fmt.Println("API key created successfully.")
	fmt.Println("API key ID:", key.ID)
	fmt.Println("API key secret:", key.Secret)
	fmt.Println("Store this secret securely. It cannot be retrieved again.")

	return nil
}

func revokeAPIKey(keyID string) error {
	pool, err := openAdmin()
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := admin.RevokeKey(
		context.Background(),
		pool,
		keyID,
	); err != nil {
		return err
	}

	fmt.Println("API key is revoked.")

	return nil
}

func readLine(prompt string) (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New(
			"this command requires an interactive terminal",
		)
	}

	fmt.Fprint(os.Stderr, prompt)

	reader := bufio.NewReader(os.Stdin)

	value, err := reader.ReadString('\n')
	if err != nil {
		return "", errors.New("could not read input")
	}

	return strings.TrimSpace(value), nil
}

func readSecret(prompt string) ([]byte, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, errors.New(
			"password input requires an interactive terminal",
		)
	}

	fmt.Fprint(os.Stderr, prompt)

	value, err := term.ReadPassword(int(os.Stdin.Fd()))

	fmt.Fprintln(os.Stderr)

	if err != nil {
		clear(value)

		return nil, errors.New(
			"could not read password securely",
		)
	}

	return value, nil
}
