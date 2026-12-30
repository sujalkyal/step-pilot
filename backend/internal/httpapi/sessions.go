package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/auth"
	"github.com/sujalkyal/step-pilot/backend/internal/identity"
)

type ownerLoginRequest struct {
	Login    *string `json:"login"`
	Password *string `json:"password"`
}

type sessionDTO struct {
	Kind      string    `json:"kind"`
	ExpiresAt time.Time `json:"expires_at"`
	CSRFToken string    `json:"csrf_token"`
}

func (a *authentication) register(
	mux *http.ServeMux,
) {
	mux.HandleFunc(
		"POST /api/v1/sessions/owner",
		a.createOwnerSession,
	)

	mux.HandleFunc(
		"POST /api/v1/sessions/visitor",
		a.createVisitorSession,
	)

	mux.HandleFunc(
		"GET /api/v1/session",
		a.getSession,
	)

	mux.HandleFunc(
		"DELETE /api/v1/session",
		a.deleteSession,
	)

	mux.HandleFunc(
		"/api/v1/sessions/owner",
		methodNotAllowed("POST"),
	)

	mux.HandleFunc(
		"/api/v1/sessions/visitor",
		methodNotAllowed("POST"),
	)

	mux.HandleFunc(
		"/api/v1/session",
		methodNotAllowed("DELETE, GET, HEAD"),
	)
}

// Session creation is public, but browser origin checks
// are still required. Bearer keys cannot create browser sessions.
func (a *authentication) allowSessionCreation(
	w http.ResponseWriter,
	r *http.Request,
) bool {
	credentials, err := readCredentials(r)
	if err != nil {
		writeAuthenticationError(w, r, err)
		return false
	}

	if credentials.kind == "bearer" {
		writeAuthenticationError(
			w,
			r,
			identity.ErrInvalidActor,
		)

		return false
	}

	if !a.trustedOrigin(r) {
		writeAuthenticationError(
			w,
			r,
			identity.ErrForbidden,
		)

		return false
	}

	return true
}

func (a *authentication) createOwnerSession(
	w http.ResponseWriter,
	r *http.Request,
) {
	if !a.allowSessionCreation(w, r) {
		return
	}

	var request ownerLoginRequest

	if !decodeJSON(w, r, 2048, &request) {
		return
	}

	if request.Login == nil ||
		request.Password == nil ||
		*request.Login == "" ||
		*request.Password == "" {
		badRequest(
			w,
			r,
			"Login and password are required.",
		)

		return
	}

	if retry := a.loginLimit.take(
		time.Now(),
	); retry != 0 {
		writeRateLimit(
			w,
			r,
			"login_limit",
			retry,
		)

		return
	}

	// Keep expensive bcrypt verification concurrency bounded.
	select {
	case a.loginGate <- struct{}{}:
		defer func() {
			<-a.loginGate
		}()

	default:
		writeRateLimit(w, r, "login_limit", 1)
		return
	}

	password := []byte(*request.Password)
	defer clear(password)

	issued, err := a.store.LoginOwner(
		r.Context(),
		*request.Login,
		password,
	)

	if err != nil {
		writeAuthenticationError(w, r, err)
		return
	}

	a.writeIssuedSession(w, r, issued)
}

func (a *authentication) createVisitorSession(
	w http.ResponseWriter,
	r *http.Request,
) {
	if !a.allowSessionCreation(w, r) {
		return
	}

	// Visitor creation accepts an empty JSON object only.
	var request struct{}

	if !decodeJSON(w, r, 1024, &request) {
		return
	}

	if retry := a.visitorLimit.take(
		time.Now(),
	); retry != 0 {
		writeRateLimit(
			w,
			r,
			"session_limit",
			retry,
		)

		return
	}

	issued, err := a.store.CreateVisitor(
		r.Context(),
	)

	if err != nil {
		writeAuthenticationError(w, r, err)
		return
	}

	a.writeIssuedSession(w, r, issued)
}

func (a *authentication) getSession(
	w http.ResponseWriter,
	r *http.Request,
) {
	session, token, err := a.browserSession(r)

	if err != nil {
		writeAuthenticationError(w, r, err)
		return
	}

	response, err := makeSessionDTO(session, token)
	if err != nil {
		unavailable(w, r)
		return
	}

	writeJSON(w, http.StatusOK, response)
}

func (a *authentication) deleteSession(
	w http.ResponseWriter,
	r *http.Request,
) {
	session, _, err := a.browserSession(r)

	if err != nil {
		writeAuthenticationError(w, r, err)
		return
	}

	if err := a.store.RevokeSession(
		r.Context(),
		session,
	); err != nil {
		writeAuthenticationError(w, r, err)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.secureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})

	w.WriteHeader(http.StatusNoContent)
}

func makeSessionDTO(
	session auth.Session,
	token string,
) (sessionDTO, error) {
	csrf, err := auth.CSRFToken(token)
	if err != nil {
		return sessionDTO{}, err
	}

	return sessionDTO{
		Kind:      session.Kind,
		ExpiresAt: session.ExpiresAt.UTC(),
		CSRFToken: csrf,
	}, nil
}

func (a *authentication) writeIssuedSession(
	w http.ResponseWriter,
	r *http.Request,
	issued auth.IssuedSession,
) {
	response, err := makeSessionDTO(
		issued.Session,
		issued.Token,
	)

	if err != nil {
		unavailable(w, r)
		return
	}

	lifetime := auth.VisitorSessionLifetime

	if issued.Session.Kind == identity.Owner {
		lifetime = auth.OwnerSessionLifetime
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    issued.Token,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.secureCookie,
		SameSite: http.SameSiteStrictMode,
		Expires:  issued.Session.ExpiresAt.UTC(),
		MaxAge:   int(lifetime / time.Second),
	})

	writeJSON(w, http.StatusCreated, response)
}

func writeRateLimit(
	w http.ResponseWriter,
	r *http.Request,
	code string,
	retryAfter int,
) {
	w.Header().Set(
		"Retry-After",
		strconv.Itoa(retryAfter),
	)

	writeError(
		w,
		r,
		http.StatusTooManyRequests,
		code,
		"Too many authentication requests. Try again later.",
		nil,
	)
}
