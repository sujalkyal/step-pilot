package identity

import "errors"

const (
	Owner   = "owner"
	Visitor = "visitor"
)

var (
	ErrInvalidActor = errors.New("invalid execution identity")
	ErrForbidden    = errors.New("operation is not permitted")
)

// Actor represents an already verified application identity.
type Actor struct {
	ProjectID        string
	Kind             string
	VisitorSessionID string
}

func (a Actor) Valid() bool {
	if a.ProjectID == "" {
		return false
	}

	switch a.Kind {
	case Owner:
		return a.VisitorSessionID == ""

	case Visitor:
		return a.VisitorSessionID != ""

	default:
		return false
	}
}

func RequireOwner(actor Actor) error {
	if !actor.Valid() {
		return ErrInvalidActor
	}

	if actor.Kind != Owner {
		return ErrForbidden
	}

	return nil
}
