package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

const (
	OwnerSessionLifetime   = 8 * time.Hour
	VisitorSessionLifetime = 24 * time.Hour
)

var ErrUnavailable = errors.New(
	"authentication service unavailable",
)

type Session struct {
	ID        string
	ProjectID string
	Kind      string
	ExpiresAt time.Time
}

func (s Session) Actor() identity.Actor {
	actor := identity.Actor{
		ProjectID: s.ProjectID,
		Kind:      s.Kind,
	}

	if s.Kind == identity.Visitor {
		actor.VisitorSessionID = s.ID
	}

	return actor
}

type IssuedSession struct {
	Session Session
	Token   string
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// LoginOwner verifies the singleton owner's credentials
// before creating a new browser session.
func (s *Store) LoginOwner(
	ctx context.Context,
	login string,
	password []byte,
) (IssuedSession, error) {
	queryCtx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)

	var projectID string
	var storedLogin string
	var passwordHash string

	err := s.pool.QueryRow(queryCtx, `
		SELECT
		    id::text,
		    owner_login,
		    owner_password_hash
		FROM steppilot.projects
		WHERE demo_version_id IS NOT NULL
	`).Scan(
		&projectID,
		&storedLogin,
		&passwordHash,
	)

	cancel()

	if errors.Is(err, pgx.ErrNoRows) {
		return IssuedSession{}, ErrUnavailable
	}

	if err != nil {
		return IssuedSession{}, postgres.DBError(
			"load owner credentials",
			err,
		)
	}

	// Verify the password even when the login is incorrect.
	// This avoids a simple username-dependent timing difference.
	// No database connection is held during bcrypt comparison.
	passwordMatches := VerifyPassword(
		passwordHash,
		password,
	)

	if login != storedLogin || !passwordMatches {
		return IssuedSession{}, identity.ErrInvalidActor
	}

	return s.issue(
		ctx,
		projectID,
		identity.Owner,
		OwnerSessionLifetime,
	)
}

// CreateVisitor issues an isolated session without signup.
func (s *Store) CreateVisitor(
	ctx context.Context,
) (IssuedSession, error) {
	return s.issue(
		ctx,
		"",
		identity.Visitor,
		VisitorSessionLifetime,
	)
}

func (s *Store) issue(
	ctx context.Context,
	projectID string,
	kind string,
	lifetime time.Duration,
) (IssuedSession, error) {
	token, digest, err := GenerateToken()
	if err != nil {
		return IssuedSession{}, err
	}

	var session Session

	err = postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `
				INSERT INTO steppilot.sessions (
				    project_id,
				    kind,
				    token_hash,
				    created_at,
				    expires_at
				)
				SELECT
				    p.id,
				    $2,
				    $3,
				    statement_timestamp(),
				    statement_timestamp()
				        + ($4::integer * INTERVAL '1 second')
				FROM steppilot.projects AS p
				WHERE p.demo_version_id IS NOT NULL
				  AND (
				      NULLIF($1::text, '') IS NULL
				      OR p.id = NULLIF($1::text, '')::uuid
				  )
				RETURNING
				    id::text,
				    project_id::text,
				    kind,
				    expires_at
			`,
				projectID,
				kind,
				digest[:],
				int32(lifetime/time.Second),
			).Scan(
				&session.ID,
				&session.ProjectID,
				&session.Kind,
				&session.ExpiresAt,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnavailable
			}

			if err != nil {
				return postgres.DBError(
					"issue browser session",
					err,
				)
			}

			return nil
		},
	)

	if err != nil {
		return IssuedSession{}, err
	}

	return IssuedSession{
		Session: session,
		Token:   token,
	}, nil
}

// LookupSession authenticates against persisted session state.
// Expired and revoked sessions are immediately rejected.
func (s *Store) LookupSession(
	ctx context.Context,
	token string,
) (Session, error) {
	digest, err := DigestToken(token)
	if err != nil {
		return Session{}, identity.ErrInvalidActor
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)
	defer cancel()

	var session Session

	err = s.pool.QueryRow(ctx, `
		SELECT
		    id::text,
		    project_id::text,
		    kind,
		    expires_at
		FROM steppilot.sessions
		WHERE token_hash = $1
		  AND revoked_at IS NULL
		  AND expires_at > statement_timestamp()
	`, digest[:]).Scan(
		&session.ID,
		&session.ProjectID,
		&session.Kind,
		&session.ExpiresAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, identity.ErrInvalidActor
	}

	if err != nil {
		return Session{}, postgres.DBError(
			"verify browser session",
			err,
		)
	}

	if !session.Actor().Valid() {
		return Session{}, identity.ErrInvalidActor
	}

	return session, nil
}

// LookupAPIKey accepts only an existing, unrevoked owner key.
func (s *Store) LookupAPIKey(
	ctx context.Context,
	token string,
) (identity.Actor, error) {
	digest, err := DigestToken(token)
	if err != nil {
		return identity.Actor{}, identity.ErrInvalidActor
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)
	defer cancel()

	var actor identity.Actor

	err = s.pool.QueryRow(ctx, `
		SELECT project_id::text
		FROM steppilot.api_keys
		WHERE key_hash = $1
		  AND revoked_at IS NULL
	`, digest[:]).Scan(
		&actor.ProjectID,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Actor{}, identity.ErrInvalidActor
	}

	if err != nil {
		return identity.Actor{}, postgres.DBError(
			"verify API key",
			err,
		)
	}

	actor.Kind = identity.Owner

	return actor, nil
}

// RevokeSession closes the authenticated browser session.
// It does not delete execution history.
func (s *Store) RevokeSession(
	ctx context.Context,
	session Session,
) error {
	return postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `
				UPDATE steppilot.sessions
				SET revoked_at = statement_timestamp()
				WHERE id = $1
				  AND project_id = $2
				  AND kind = $3
				  AND revoked_at IS NULL
				  AND expires_at > statement_timestamp()
			`,
				session.ID,
				session.ProjectID,
				session.Kind,
			)

			if err != nil {
				return postgres.DBError(
					"revoke browser session",
					err,
				)
			}

			if tag.RowsAffected() != 1 {
				return identity.ErrInvalidActor
			}

			return nil
		},
	)
}
