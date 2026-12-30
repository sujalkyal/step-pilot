package httpapi

import (
	"net/http"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

// ActorResolver establishes an already verified caller identity.
// Production uses credential verification; tests may supply
// trusted fixture identities.
type ActorResolver func(
	r *http.Request,
) (run.Actor, error)

type API struct {
	runs      *run.Store
	workflows *workflow.Store
	registry  *action.Registry
	ready     func() bool
	resolve   ActorResolver
}

type actorHandler func(
	http.ResponseWriter,
	*http.Request,
	run.Actor,
)

func New(
	runs *run.Store,
	workflows *workflow.Store,
	registry *action.Registry,
	ready func() bool,
	resolve ActorResolver,
) http.Handler {
	return newRouter(
		runs,
		workflows,
		registry,
		ready,
		resolve,
		nil,
	)
}

func newRouter(
	runs *run.Store,
	workflows *workflow.Store,
	registry *action.Registry,
	ready func() bool,
	resolve ActorResolver,
	security *authentication,
) http.Handler {
	a := &API{
		runs:      runs,
		workflows: workflows,
		registry:  registry,
		ready:     ready,
		resolve:   resolve,
	}

	mux := http.NewServeMux()

	mux.HandleFunc(
		"GET /api/v1/demo",
		a.withActor(a.getDemo),
	)

	mux.HandleFunc(
		"POST /api/v1/demo/runs",
		a.withActor(a.startDemo),
	)

	mux.HandleFunc(
		"GET /api/v1/runs",
		a.withActor(a.listRuns),
	)

	mux.HandleFunc(
		"GET /api/v1/runs/{run_id}",
		a.withActor(a.getRun),
	)

	mux.HandleFunc(
		"/api/v1/demo",
		methodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		"/api/v1/demo/runs",
		methodNotAllowed("POST"),
	)

	mux.HandleFunc(
		"/api/v1/runs",
		methodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		"/api/v1/runs/{run_id}",
		methodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		"/api/v1/",
		func(w http.ResponseWriter, r *http.Request) {
			writeError(
				w, r, http.StatusNotFound,
				"not_found",
				"The requested resource was not found.",
				nil,
			)
		},
	)

	a.registerAuthoring(mux)

	if security != nil {
		security.register(mux)
	}

	return withRequestID(mux)
}

func (a *API) withActor(
	next actorHandler,
) http.HandlerFunc {
	return func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if a.resolve == nil {
			writeRunError(w, r, run.ErrInvalidActor)
			return
		}

		actor, err := a.resolve(r)

		if err != nil {
			writeAuthenticationError(w, r, err)
			return
		}

		if !actor.Valid() {
			writeRunError(w, r, run.ErrInvalidActor)
			return
		}

		next(w, r, actor)
	}
}

func methodNotAllowed(
	allow string,
) http.HandlerFunc {
	return func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.Header().Set("Allow", allow)

		writeError(
			w, r, http.StatusMethodNotAllowed,
			"method_not_allowed",
			"This HTTP method is not supported.",
			nil,
		)
	}
}

func (a *API) withOwner(
	next actorHandler,
) http.HandlerFunc {
	return a.withActor(func(
		w http.ResponseWriter,
		r *http.Request,
		actor run.Actor,
	) {
		if err := identity.RequireOwner(actor); err != nil {
			writeRunError(w, r, err)
			return
		}

		next(w, r, actor)
	})
}

func (a *API) registerAuthoring(mux *http.ServeMux) {
	mux.HandleFunc(
		"GET /api/v1/actions",
		a.withOwner(a.getActions),
	)

	mux.HandleFunc(
		"GET /api/v1/workflows",
		a.withOwner(a.listWorkflows),
	)

	mux.HandleFunc(
		"POST /api/v1/workflows",
		a.withOwner(a.createWorkflow),
	)

	mux.HandleFunc(
		"GET /api/v1/workflows/{workflow_id}",
		a.withOwner(a.getWorkflow),
	)

	mux.HandleFunc(
		"PUT /api/v1/workflows/{workflow_id}/draft",
		a.withOwner(a.replaceDraft),
	)

	mux.HandleFunc(
		"POST /api/v1/workflows/{workflow_id}/validate",
		a.withOwner(a.validateDraft),
	)

	mux.HandleFunc(
		"POST /api/v1/workflows/{workflow_id}/versions",
		a.withOwner(a.publishVersion),
	)

	mux.HandleFunc(
		"GET /api/v1/workflows/{workflow_id}/versions",
		a.withOwner(a.listVersions),
	)

	mux.HandleFunc(
		"GET /api/v1/workflows/{workflow_id}/versions/{version_id}",
		a.withOwner(a.getVersion),
	)

	mux.HandleFunc(
		"POST /api/v1/workflows/{workflow_id}/runs",
		a.withOwner(a.startPrivateRun),
	)

	mux.HandleFunc(
		"/api/v1/actions",
		methodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		"/api/v1/workflows",
		methodNotAllowed("GET, HEAD, POST"),
	)

	mux.HandleFunc(
		"/api/v1/workflows/{workflow_id}",
		methodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		"/api/v1/workflows/{workflow_id}/draft",
		methodNotAllowed("PUT"),
	)

	mux.HandleFunc(
		"/api/v1/workflows/{workflow_id}/validate",
		methodNotAllowed("POST"),
	)

	mux.HandleFunc(
		"/api/v1/workflows/{workflow_id}/versions",
		methodNotAllowed("GET, HEAD, POST"),
	)

	mux.HandleFunc(
		"/api/v1/workflows/{workflow_id}/versions/{version_id}",
		methodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		"/api/v1/workflows/{workflow_id}/runs",
		methodNotAllowed("POST"),
	)
}
