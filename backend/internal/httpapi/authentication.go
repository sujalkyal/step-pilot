package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/auth"
	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

const sessionCookieName = "steppilot_session"

var errMultipleCredentials = errors.New(
	"multiple authentication credentials",
)

type credential struct {
	kind  string
	token string
}

type authentication struct {
	store        *auth.Store
	publicOrigin string
	secureCookie bool

	loginLimit   rateWindow
	visitorLimit rateWindow

	loginGate chan struct{}
}

// NewAuthenticated constructs the production HTTP API.
//
// Existing trusted test fixtures can continue using New.
func NewAuthenticated(
	runs *run.Store,
	workflows *workflow.Store,
	registry *action.Registry,
	ready func() bool,
	store *auth.Store,
	publicOrigin string,
	secureCookie bool,
) http.Handler {
	security := &authentication{
		store:        store,
		publicOrigin: publicOrigin,
		secureCookie: secureCookie,

		loginLimit: rateWindow{
			limit: 5,
		},

		visitorLimit: rateWindow{
			limit: 30,
		},

		loginGate: make(chan struct{}, 1),
	}

	return newRouter(
		runs,
		workflows,
		registry,
		ready,
		security.resolve,
		security,
	)
}

// readCredentials separates cookie authentication from
// bearer authentication. Ambiguous credentials are rejected.
func readCredentials(
	r *http.Request,
) (credential, error) {
	authorization := r.Header.Values("Authorization")

	var sessionCookies []string

	for _, line := range r.Header.Values("Cookie") {
		for _, part := range strings.Split(line, ";") {
			name, value, _ := strings.Cut(
				strings.TrimSpace(part),
				"=",
			)

			if strings.TrimSpace(name) == sessionCookieName {
				sessionCookies = append(
					sessionCookies,
					value,
				)
			}
		}
	}

	if len(authorization) > 1 ||
		len(sessionCookies) > 1 ||
		(len(authorization) != 0 &&
			len(sessionCookies) != 0) {
		return credential{}, errMultipleCredentials
	}

	if len(authorization) == 1 {
		parts := strings.Fields(authorization[0])

		if len(parts) != 2 ||
			!strings.EqualFold(parts[0], "Bearer") {
			return credential{}, identity.ErrInvalidActor
		}

		return credential{
			kind:  "bearer",
			token: parts[1],
		}, nil
	}

	if len(sessionCookies) == 1 {
		return credential{
			kind:  "cookie",
			token: sessionCookies[0],
		}, nil
	}

	return credential{}, nil
}

func (a *authentication) trustedOrigin(
	r *http.Request,
) bool {
	origins := r.Header.Values("Origin")

	return len(origins) == 1 &&
		origins[0] == a.publicOrigin
}

func (a *authentication) allowBrowserMutation(
	r *http.Request,
	sessionToken string,
) bool {
	provided := r.Header.Values("X-CSRF-Token")

	return a.trustedOrigin(r) &&
		len(provided) == 1 &&
		auth.VerifyCSRF(sessionToken, provided[0])
}

func (a *authentication) resolve(
	r *http.Request,
) (identity.Actor, error) {
	credentials, err := readCredentials(r)
	if err != nil {
		return identity.Actor{}, err
	}

	switch credentials.kind {
	case "bearer":
		// Bearer credentials never rely on browser cookies.
		return a.store.LookupAPIKey(
			r.Context(),
			credentials.token,
		)

	case "cookie":
		session, err := a.store.LookupSession(
			r.Context(),
			credentials.token,
		)

		if err != nil {
			return identity.Actor{}, err
		}

		if r.Method != http.MethodGet &&
			r.Method != http.MethodHead {
			if !a.allowBrowserMutation(
				r,
				credentials.token,
			) {
				return identity.Actor{},
					identity.ErrForbidden
			}
		}

		return session.Actor(), nil

	default:
		return identity.Actor{},
			identity.ErrInvalidActor
	}
}

// browserSession authenticates session-only operations.
// API keys cannot inspect or revoke browser sessions.
func (a *authentication) browserSession(
	r *http.Request,
) (auth.Session, string, error) {
	credentials, err := readCredentials(r)
	if err != nil {
		return auth.Session{}, "", err
	}

	if credentials.kind != "cookie" {
		return auth.Session{}, "",
			identity.ErrInvalidActor
	}

	session, err := a.store.LookupSession(
		r.Context(),
		credentials.token,
	)

	if err != nil {
		return auth.Session{}, "", err
	}

	if r.Method != http.MethodGet &&
		r.Method != http.MethodHead {
		if !a.allowBrowserMutation(
			r,
			credentials.token,
		) {
			return auth.Session{}, "",
				identity.ErrForbidden
		}
	}

	return session, credentials.token, nil
}

func writeAuthenticationError(
	w http.ResponseWriter,
	r *http.Request,
	err error,
) {
	switch {
	case errors.Is(err, errMultipleCredentials):
		badRequest(
			w,
			r,
			"Supply exactly one authentication credential.",
		)

	case errors.Is(err, identity.ErrInvalidActor),
		errors.Is(err, identity.ErrForbidden):
		writeRunError(w, r, err)

	default:
		unavailable(w, r)
	}
}
