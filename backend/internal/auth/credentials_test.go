package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestPasswordHashing(t *testing.T) {
	// Synthetic test value, never an operational credential.
	password := []byte("synthetic-test-password-123")

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}

	if hash == string(password) {
		t.Fatal("password must not be stored as plaintext")
	}

	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil || cost != PasswordCost {
		t.Fatal("unexpected bcrypt cost")
	}

	if !VerifyPassword(hash, password) {
		t.Fatal("correct password was rejected")
	}

	if VerifyPassword(hash, []byte("incorrect-password")) {
		t.Fatal("incorrect password was accepted")
	}

	if VerifyPassword("not-a-bcrypt-hash", password) {
		t.Fatal("invalid stored hash was accepted")
	}

	otherHash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}

	if hash == otherHash {
		t.Fatal("password hashes should have independent salts")
	}
}

func TestInvalidPasswords(t *testing.T) {
	tests := [][]byte{
		nil,
		[]byte("too-short"),
		[]byte(strings.Repeat("a", 73)),
		[]byte(strings.Repeat("é", 37)),
		[]byte("invalid\x00password-123"),
		{0xff, 0xfe},
	}

	for _, password := range tests {
		if _, err := HashPassword(password); err == nil {
			t.Fatal("invalid password was accepted")
		}
	}
}

func TestTokenGenerationAndDigest(t *testing.T) {
	token, digest, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != TokenBytes {
		t.Fatal("unexpected token encoding")
	}

	if got := sha256.Sum256(raw); got != digest {
		t.Fatal("unexpected stored digest")
	}

	verifiedDigest, err := DigestToken(token)
	if err != nil || verifiedDigest != digest {
		t.Fatal("credential digest did not match")
	}

	anotherToken, anotherDigest, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	if token == anotherToken || digest == anotherDigest {
		t.Fatal("independent credentials must differ")
	}
}

func TestRejectInvalidTokens(t *testing.T) {
	tests := []string{
		"",
		"invalid",
		strings.Repeat("!", 43),
		strings.Repeat("A", 42),
		strings.Repeat("A", 44),
		strings.Repeat("A", 43) + "=",
	}

	for _, token := range tests {
		if _, err := DigestToken(token); err == nil {
			t.Fatal("invalid token was accepted")
		}
	}
}
