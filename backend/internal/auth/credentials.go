package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	PasswordMinCharacters = 15
	PasswordMaxBytes      = 72
	PasswordCost          = 12

	TokenBytes = 32
)

var (
	ErrInvalidPassword = errors.New(
		"password must contain at least 15 characters, at most 72 bytes, and valid text",
	)

	ErrInvalidToken = errors.New("invalid credential")
)

// HashPassword validates a newly chosen owner password and
// creates its bcrypt hash. Only the hash is stored.
func HashPassword(password []byte) (string, error) {
	if !utf8.Valid(password) ||
		utf8.RuneCount(password) < PasswordMinCharacters ||
		len(password) > PasswordMaxBytes ||
		bytes.IndexByte(password, 0) >= 0 {
		return "", ErrInvalidPassword
	}

	hash, err := bcrypt.GenerateFromPassword(
		password,
		PasswordCost,
	)

	if err != nil {
		return "", errors.New("could not hash password")
	}

	return string(hash), nil
}

// VerifyPassword compares a supplied password with its stored hash.
func VerifyPassword(hash string, password []byte) bool {
	if len(password) == 0 ||
		len(password) > PasswordMaxBytes ||
		!utf8.Valid(password) ||
		bytes.IndexByte(password, 0) >= 0 {
		return false
	}

	return bcrypt.CompareHashAndPassword(
		[]byte(hash),
		password,
	) == nil
}

// GenerateToken returns an opaque transport credential and its
// storage digest. The raw token must never be stored in PostgreSQL.
func GenerateToken() (
	string,
	[sha256.Size]byte,
	error,
) {
	var raw [TokenBytes]byte

	if _, err := rand.Read(raw[:]); err != nil {
		return "", [sha256.Size]byte{},
			errors.New("could not generate credential")
	}

	defer clear(raw[:])

	token := base64.RawURLEncoding.EncodeToString(raw[:])
	digest := sha256.Sum256(raw[:])

	return token, digest, nil
}

// DigestToken validates the canonical transport encoding and
// calculates the same digest used when the credential was issued.
func DigestToken(token string) (
	[sha256.Size]byte,
	error,
) {
	raw, err := decodeToken(token)
	if err != nil {
		return [sha256.Size]byte{}, err
	}

	defer clear(raw)

	return sha256.Sum256(raw), nil
}

func decodeToken(token string) ([]byte, error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(TokenBytes) {
		return nil, ErrInvalidToken
	}

	raw, err := base64.RawURLEncoding.Strict().DecodeString(
		token,
	)

	if err != nil || len(raw) != TokenBytes {
		return nil, ErrInvalidToken
	}

	return raw, nil
}
