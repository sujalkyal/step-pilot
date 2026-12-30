package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
)

const csrfLabel = "steppilot:csrf:v1:"

// CSRFToken derives a distinct value from the opaque
// browser session credential.
//
// The raw session credential remains inside the HttpOnly cookie.
func CSRFToken(sessionToken string) (string, error) {
	raw, err := decodeToken(sessionToken)
	if err != nil {
		return "", err
	}
	defer clear(raw)

	hash := sha256.New()

	_, _ = hash.Write([]byte(csrfLabel))
	_, _ = hash.Write(raw)

	return base64.RawURLEncoding.EncodeToString(
		hash.Sum(nil),
	), nil
}

func VerifyCSRF(
	sessionToken string,
	providedToken string,
) bool {
	expected, err := CSRFToken(sessionToken)
	if err != nil {
		return false
	}

	return subtle.ConstantTimeCompare(
		[]byte(expected),
		[]byte(providedToken),
	) == 1
}
