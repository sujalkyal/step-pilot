package auth

import "testing"

func TestCSRFToken(t *testing.T) {
	first, _, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	second, _, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	token, err := CSRFToken(first)
	if err != nil {
		t.Fatal(err)
	}

	repeated, err := CSRFToken(first)
	if err != nil || repeated != token {
		t.Fatal("CSRF token must be stable within a session")
	}

	if token == first {
		t.Fatal("CSRF token must differ from session credential")
	}

	if !VerifyCSRF(first, token) {
		t.Fatal("valid CSRF token rejected")
	}

	if VerifyCSRF(second, token) {
		t.Fatal("another session's CSRF token was accepted")
	}

	if VerifyCSRF(first, "") {
		t.Fatal("empty CSRF token was accepted")
	}

	if _, err := CSRFToken("invalid"); err == nil {
		t.Fatal("malformed session token was accepted")
	}
}
