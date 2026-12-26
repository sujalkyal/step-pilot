package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

const (
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"

	DefaultRunTimeout  = 30 * time.Second
	DefaultStepTimeout = 5 * time.Second
	recordTimeout      = 5 * time.Second
)

type Outcome struct {
	Status       string
	Output       map[string]string
	ErrorCode    string
	ErrorMessage string
}

// Recorder represents the execution-specific persistence boundary.
//
// A successful return means the requested transition was committed.
//
// In M4, the PostgreSQL run store will implement this contract.
type Recorder interface {
	StartStep(
		ctx context.Context,
		stepKey string,
		resolvedInput map[string]string,
	) error

	FinishStep(
		ctx context.Context,
		stepKey string,
		outcome Outcome,
		terminal bool,
	) error
}

type executeAction func(
	ctx context.Context,
	name string,
	operation string,
	input map[string]string,
	scenario string,
) (map[string]string, error)

type Engine struct {
	registry    *action.Registry
	execute     executeAction
	runTimeout  time.Duration
	stepTimeout time.Duration
}

func New(registry *action.Registry) *Engine {
	return &Engine{
		registry:    registry,
		execute:     registry.Execute,
		runTimeout:  DefaultRunTimeout,
		stepTimeout: DefaultStepTimeout,
	}
}

func (e *Engine) Execute(
	ctx context.Context,
	definition workflow.Definition,
	input map[string]string,
	scenario string,
	recorder Recorder,
) (Outcome, error) {
	if recorder == nil {
		return Outcome{}, errors.New(
			"an execution recorder is required",
		)
	}

	if issues := workflow.Validate(
		definition,
		e.registry,
	); len(issues) != 0 {
		return Outcome{}, fmt.Errorf(
			"workflow definition contains %d validation issues",
			len(issues),
		)
	}

	if err := workflow.ValidateInput(
		definition,
		input,
	); err != nil {
		return Outcome{}, err
	}

	if scenario != action.ScenarioNormal &&
		scenario != action.ScenarioFailProvision {
		return Outcome{}, errors.New(
			"unsupported execution scenario",
		)
	}

	runCtx, cancelRun := context.WithTimeout(
		ctx,
		e.runTimeout,
	)
	defer cancelRun()

	originalInput := maps.Clone(input)

	outputs := make(map[string]map[string]string)

	for index, step := range definition.Steps {
		resolvedInput, resolveErr := Resolve(
			step.Inputs,
			originalInput,
			outputs,
		)

		// Persist the start before invoking an action.
		// This uses a separate bounded context so an expired
		// execution deadline can still be recorded safely.
		startCtx, cancelStart := recordingContext(ctx)

		err := recorder.StartStep(
			startCtx,
			step.Key,
			maps.Clone(resolvedInput),
		)

		cancelStart()

		if err != nil {
			return Outcome{}, fmt.Errorf(
				"record step start: %w",
				err,
			)
		}

		var outcome Outcome

		switch {
		case runCtx.Err() != nil:
			outcome = failureOutcome(runCtx.Err())

		case resolveErr != nil:
			outcome = Outcome{
				Status:       StatusFailed,
				ErrorCode:    "input_resolution_failed",
				ErrorMessage: "A required step input could not be resolved.",
			}

		default:
			outcome = e.executeStep(
				runCtx,
				step,
				resolvedInput,
				scenario,
			)
		}

		terminal := outcome.Status == StatusFailed ||
			index == len(definition.Steps)-1

		// Do not use the potentially expired action context
		// when persisting the final outcome.
		finishCtx, cancelFinish := recordingContext(ctx)

		persistedOutcome := outcome
		persistedOutcome.Output = maps.Clone(outcome.Output)

		err = recorder.FinishStep(
			finishCtx,
			step.Key,
			persistedOutcome,
			terminal,
		)

		cancelFinish()

		if err != nil {
			// Persistence failed. We cannot safely determine
			// whether the transition was committed.
			// Never continue executing downstream steps.
			return Outcome{}, fmt.Errorf(
				"record step outcome: %w",
				err,
			)
		}

		if outcome.Status == StatusFailed {
			return outcome, nil
		}

		// Only expose a step's output to subsequent steps
		// after its successful persistence.
		outputs[step.Key] = maps.Clone(outcome.Output)

		if terminal {
			return outcome, nil
		}
	}

	// Validation prevents empty executable workflows.
	return Outcome{}, errors.New(
		"workflow ended without a terminal outcome",
	)
}

func (e *Engine) executeStep(
	ctx context.Context,
	step workflow.Step,
	input map[string]string,
	scenario string,
) Outcome {
	stepCtx, cancel := context.WithTimeout(
		ctx,
		e.stepTimeout,
	)
	defer cancel()

	if err := stepCtx.Err(); err != nil {
		return failureOutcome(err)
	}

	output, err := e.execute(
		stepCtx,
		step.Action,
		step.OperationName(),
		input,
		scenario,
	)

	// Ignore results returned after the execution deadline.
	if ctxErr := stepCtx.Err(); ctxErr != nil {
		return failureOutcome(ctxErr)
	}

	if err != nil {
		return failureOutcome(err)
	}

	if err := workflow.ValidateValueObject(output); err != nil {
		return Outcome{
			Status:       StatusFailed,
			ErrorCode:    "invalid_action_output",
			ErrorMessage: "The action returned an invalid or oversized output object.",
		}
	}

	return Outcome{
		Status: StatusSucceeded,
		Output: maps.Clone(output),
	}
}

func failureOutcome(err error) Outcome {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return Outcome{
			Status:       StatusFailed,
			ErrorCode:    "action_timeout",
			ErrorMessage: "The execution deadline was exceeded.",
		}

	case errors.Is(err, context.Canceled):
		return Outcome{
			Status:       StatusFailed,
			ErrorCode:    "action_cancelled",
			ErrorMessage: "The active operation was cancelled.",
		}
	}

	var failure *action.Failure

	if errors.As(err, &failure) {
		return Outcome{
			Status:       StatusFailed,
			ErrorCode:    failure.Code,
			ErrorMessage: failure.Message,
		}
	}

	// Unexpected internal errors are not exposed directly
	// through execution history.
	return Outcome{
		Status:       StatusFailed,
		ErrorCode:    "action_failed",
		ErrorMessage: "The action could not be completed.",
	}
}

func recordingContext(
	ctx context.Context,
) (context.Context, context.CancelFunc) {
	return context.WithTimeout(
		context.WithoutCancel(ctx),
		recordTimeout,
	)
}
