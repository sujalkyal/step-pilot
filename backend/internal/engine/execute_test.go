package engine

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

type recordedStart struct {
	key   string
	input map[string]string
}

type recordedFinish struct {
	key      string
	outcome  Outcome
	terminal bool
}

// This test double records the transitions requested by
// the real engine. It does not implement execution logic.
type recordingRecorder struct {
	starts      []recordedStart
	finishes    []recordedFinish
	events      []string
	startError  error
	finishError error
	afterFinish func()
}

func (r *recordingRecorder) StartStep(
	ctx context.Context,
	key string,
	input map[string]string,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if r.startError != nil {
		return r.startError
	}

	r.starts = append(r.starts, recordedStart{
		key:   key,
		input: maps.Clone(input),
	})

	r.events = append(r.events, key+".started")

	return nil
}

func (r *recordingRecorder) FinishStep(
	ctx context.Context,
	key string,
	outcome Outcome,
	terminal bool,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if r.finishError != nil {
		return r.finishError
	}

	outcome.Output = maps.Clone(outcome.Output)

	r.finishes = append(r.finishes, recordedFinish{
		key:      key,
		outcome:  outcome,
		terminal: terminal,
	})

	r.events = append(
		r.events,
		key+"."+outcome.Status,
	)

	if r.afterFinish != nil {
		r.afterFinish()
	}

	return nil
}

func loadExample(
	t *testing.T,
	name string,
) workflow.Definition {
	t.Helper()

	path := filepath.Join(
		"..",
		"..",
		"..",
		"examples",
		name,
	)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read example: %v", err)
	}

	var definition workflow.Definition

	if err := json.Unmarshal(data, &definition); err != nil {
		t.Fatalf("decode example: %v", err)
	}

	return definition
}

func onboardingInput() map[string]string {
	return map[string]string{
		"email": "demo@example.invalid",
		"plan":  "Starter",
	}
}

func TestSuccessfulOnboarding(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	engine := New(action.NewRegistry())
	recorder := &recordingRecorder{}

	result, err := engine.Execute(
		context.Background(),
		definition,
		onboardingInput(),
		action.ScenarioNormal,
		recorder,
	)

	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}

	if result.Status != StatusSucceeded {
		t.Fatalf("unexpected outcome: %+v", result)
	}

	if result.Output["notification_id"] != "N91" {
		t.Fatalf("unexpected final output: %v", result.Output)
	}

	expectedEvents := []string{
		"verify.started",
		"verify.succeeded",
		"pay.started",
		"pay.succeeded",
		"provision.started",
		"provision.succeeded",
		"welcome.started",
		"welcome.succeeded",
	}

	if !slices.Equal(
		recorder.events,
		expectedEvents,
	) {
		t.Fatalf(
			"unexpected execution order: %v",
			recorder.events,
		)
	}

	expectedInputs := []map[string]string{
		{
			"email": "demo@example.invalid",
		},
		{
			"customer_id": "C17",
			"plan":        "Starter",
		},
		{
			"customer_id": "C17",
			"receipt_id":  "P43",
		},
		{
			"account_id": "A08",
			"email":      "demo@example.invalid",
		},
	}

	if len(recorder.starts) != len(expectedInputs) {
		t.Fatal("unexpected number of started steps")
	}

	if len(recorder.finishes) != len(expectedInputs) {
		t.Fatal("unexpected number of completed steps")
	}

	for i, expected := range expectedInputs {
		if !maps.Equal(
			recorder.starts[i].input,
			expected,
		) {
			t.Fatalf(
				"step %d expected input %v, got %v",
				i+1,
				expected,
				recorder.starts[i].input,
			)
		}

		expectedTerminal := i == len(expectedInputs)-1

		if recorder.finishes[i].terminal != expectedTerminal {
			t.Fatalf("unexpected terminal flag for step %d", i+1)
		}
	}
}

func TestFailedProvisionStopsWorkflow(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	registry := action.NewRegistry()
	engine := New(registry)
	recorder := &recordingRecorder{}

	var invoked []string

	// Track actual handler invocation independently of
	// recorded transitions.
	engine.execute = func(
		ctx context.Context,
		name string,
		operation string,
		input map[string]string,
		scenario string,
	) (map[string]string, error) {
		invoked = append(invoked, operation)

		return registry.Execute(
			ctx,
			name,
			operation,
			input,
			scenario,
		)
	}

	result, err := engine.Execute(
		context.Background(),
		definition,
		onboardingInput(),
		action.ScenarioFailProvision,
		recorder,
	)

	if err != nil {
		t.Fatalf(
			"business failure should be an outcome, not an infrastructure error: %v",
			err,
		)
	}

	if result.Status != StatusFailed ||
		result.ErrorCode != "provision_failed" {
		t.Fatalf("unexpected result: %+v", result)
	}

	if result.Output != nil {
		t.Fatal("failed workflow must not produce final output")
	}

	expectedInvocations := []string{
		"verify_email",
		"simulate_payment",
		"provision_account",
	}

	if !slices.Equal(invoked, expectedInvocations) {
		t.Fatalf("unexpected action invocations: %v", invoked)
	}

	expectedEvents := []string{
		"verify.started",
		"verify.succeeded",
		"pay.started",
		"pay.succeeded",
		"provision.started",
		"provision.failed",
	}

	if !slices.Equal(
		recorder.events,
		expectedEvents,
	) {
		t.Fatalf("unexpected transitions: %v", recorder.events)
	}

	if len(recorder.starts) != 3 ||
		len(recorder.finishes) != 3 {
		t.Fatal("expected exactly three started and finished steps")
	}

	if recorder.finishes[0].outcome.Output["customer_id"] != "C17" {
		t.Fatal("verification output was lost")
	}

	if recorder.finishes[1].outcome.Output["receipt_id"] != "P43" {
		t.Fatal("payment output was lost")
	}

	expectedProvisionInput := map[string]string{
		"customer_id": "C17",
		"receipt_id":  "P43",
	}

	if !maps.Equal(
		recorder.starts[2].input,
		expectedProvisionInput,
	) {
		t.Fatal("incorrect resolved provisioning input")
	}

	if recorder.finishes[2].outcome.Output != nil {
		t.Fatal("failed provisioning must have no output")
	}

	if !recorder.finishes[2].terminal {
		t.Fatal("failed provisioning must terminate the workflow")
	}
}

func TestSupportTicketUsesSameEngine(t *testing.T) {
	definition := loadExample(t, "support-ticket.json")

	engine := New(action.NewRegistry())
	recorder := &recordingRecorder{}

	result, err := engine.Execute(
		context.Background(),
		definition,
		map[string]string{
			"topic":    "Cannot sign in",
			"severity": "high",
		},
		action.ScenarioNormal,
		recorder,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := map[string]string{
		"title":    "Cannot sign in",
		"severity": "high",
	}

	if result.Status != StatusSucceeded ||
		!maps.Equal(result.Output, expected) {
		t.Fatalf("unexpected ticket outcome: %+v", result)
	}

	expectedEvents := []string{
		"title.started",
		"title.succeeded",
		"preview.started",
		"preview.succeeded",
	}

	if !slices.Equal(
		recorder.events,
		expectedEvents,
	) {
		t.Fatalf("unexpected execution order: %v", recorder.events)
	}
}

func TestInvalidInputPreventsExecution(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	engine := New(action.NewRegistry())

	tests := []map[string]string{
		{
			"email": "demo@example.invalid",
		},
		{
			"email": "demo@example.invalid",
			"plan":  "Starter",
			"extra": "unexpected",
		},
		{
			"email": strings.Repeat("a", 9*1024),
			"plan":  "Starter",
		},
	}

	for _, input := range tests {
		recorder := &recordingRecorder{}

		_, err := engine.Execute(
			context.Background(),
			definition,
			input,
			action.ScenarioNormal,
			recorder,
		)

		if err == nil {
			t.Fatal("expected input validation error")
		}

		if len(recorder.starts) != 0 {
			t.Fatal("invalid input must not start any step")
		}
	}
}

func TestInvalidDefinitionPreventsExecution(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	definition.Steps[0].Inputs["email"] =
		"steps.welcome.notification_id"

	engine := New(action.NewRegistry())
	recorder := &recordingRecorder{}

	_, err := engine.Execute(
		context.Background(),
		definition,
		onboardingInput(),
		action.ScenarioNormal,
		recorder,
	)

	if err == nil {
		t.Fatal("expected workflow validation error")
	}

	if len(recorder.events) != 0 {
		t.Fatal("invalid workflow must not enter execution")
	}
}

func TestOversizedActionOutput(t *testing.T) {
	definition := workflow.Definition{
		SchemaVersion: 1,
		Name:          "Large output test",
		InputFields: map[string]string{
			"topic": "string",
		},
		Steps: []workflow.Step{
			{
				Key:    "copy",
				Label:  "Duplicate field",
				Action: "select",
				Inputs: map[string]string{
					"first":  "input.topic",
					"second": "input.topic",
				},
			},
		},
	}

	engine := New(action.NewRegistry())
	recorder := &recordingRecorder{}

	// The original input is below 8 KiB, but selecting
	// the same value twice produces an oversized output.
	result, err := engine.Execute(
		context.Background(),
		definition,
		map[string]string{
			"topic": strings.Repeat("a", 5*1024),
		},
		action.ScenarioNormal,
		recorder,
	)

	if err != nil {
		t.Fatalf("unexpected infrastructure error: %v", err)
	}

	if result.Status != StatusFailed ||
		result.ErrorCode != "invalid_action_output" {
		t.Fatalf("expected oversized output failure, got %+v", result)
	}

	if result.Output != nil {
		t.Fatal("invalid output must not be retained as success")
	}
}

func TestActionDeadlineIgnoresLateResult(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	engine := New(action.NewRegistry())
	engine.stepTimeout = 20 * time.Millisecond

	recorder := &recordingRecorder{}

	engine.execute = func(
		ctx context.Context,
		_ string,
		_ string,
		_ map[string]string,
		_ string,
	) (map[string]string, error) {
		// Wait until the deadline, then deliberately return
		// a successful result that must be ignored.
		<-ctx.Done()

		return map[string]string{
			"customer_id": "C17",
		}, nil
	}

	result, err := engine.Execute(
		context.Background(),
		definition,
		onboardingInput(),
		action.ScenarioNormal,
		recorder,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Status != StatusFailed ||
		result.ErrorCode != "action_timeout" {
		t.Fatalf("unexpected timeout outcome: %+v", result)
	}

	if result.Output != nil {
		t.Fatal("late output must be discarded")
	}

	if len(recorder.starts) != 1 ||
		len(recorder.finishes) != 1 {
		t.Fatal("only the timed-out step should have executed")
	}

	if !recorder.finishes[0].terminal {
		t.Fatal("timeout should terminate the workflow")
	}
}

func TestExpiredRunDeadlinePreventsInvocation(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	engine := New(action.NewRegistry())
	recorder := &recordingRecorder{}

	engine.execute = func(
		_ context.Context,
		_ string,
		_ string,
		_ map[string]string,
		_ string,
	) (map[string]string, error) {
		t.Fatal("expired execution must not invoke an action")
		return nil, nil
	}

	ctx, cancel := context.WithDeadline(
		context.Background(),
		time.Now().Add(-time.Second),
	)
	defer cancel()

	result, err := engine.Execute(
		ctx,
		definition,
		onboardingInput(),
		action.ScenarioNormal,
		recorder,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.ErrorCode != "action_timeout" {
		t.Fatalf("expected deadline failure, got %+v", result)
	}

	if len(recorder.starts) != 1 ||
		len(recorder.finishes) != 1 {
		t.Fatal("expected one recorded failed attempt")
	}
}

func TestCancellationBetweenSteps(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	registry := action.NewRegistry()
	engine := New(registry)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	recorder := &recordingRecorder{
		afterFinish: cancel,
	}

	invocations := 0

	engine.execute = func(
		ctx context.Context,
		name string,
		operation string,
		input map[string]string,
		scenario string,
	) (map[string]string, error) {
		invocations++

		return registry.Execute(
			ctx,
			name,
			operation,
			input,
			scenario,
		)
	}

	result, err := engine.Execute(
		ctx,
		definition,
		onboardingInput(),
		action.ScenarioNormal,
		recorder,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.ErrorCode != "action_cancelled" {
		t.Fatalf("unexpected outcome: %+v", result)
	}

	if invocations != 1 {
		t.Fatal("no additional action should execute after cancellation")
	}

	if len(recorder.finishes) != 2 {
		t.Fatal("expected successful first step and failed second step")
	}

	if recorder.finishes[1].key != "pay" ||
		!recorder.finishes[1].terminal {
		t.Fatal("expected terminal failure at the next step")
	}
}

func TestPersistenceFailureStopsExecution(t *testing.T) {
	definition := loadExample(t, "onboarding.json")

	storageError := errors.New("simulated storage failure")

	tests := []struct {
		name                string
		startError          error
		finishError         error
		expectedInvocations int
	}{
		{
			name:                "start persistence fails",
			startError:          storageError,
			expectedInvocations: 0,
		},
		{
			name:                "result persistence fails",
			finishError:         storageError,
			expectedInvocations: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := action.NewRegistry()
			engine := New(registry)

			recorder := &recordingRecorder{
				startError:  tt.startError,
				finishError: tt.finishError,
			}

			invocations := 0

			engine.execute = func(
				ctx context.Context,
				name string,
				operation string,
				input map[string]string,
				scenario string,
			) (map[string]string, error) {
				invocations++

				return registry.Execute(
					ctx,
					name,
					operation,
					input,
					scenario,
				)
			}

			_, err := engine.Execute(
				context.Background(),
				definition,
				onboardingInput(),
				action.ScenarioNormal,
				recorder,
			)

			if !errors.Is(err, storageError) {
				t.Fatalf(
					"expected storage failure, got %v",
					err,
				)
			}

			if invocations != tt.expectedInvocations {
				t.Fatalf(
					"expected %d invocations, got %d",
					tt.expectedInvocations,
					invocations,
				)
			}
		})
	}
}
