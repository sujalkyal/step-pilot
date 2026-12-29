package page

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

const (
	DefaultLimit = 20
	MaxLimit     = 50
)

var ErrInvalid = errors.New("invalid pagination parameters")

var uuidPattern = regexp.MustCompile(
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`,
)

func ValidUUID(value string) bool {
	return uuidPattern.MatchString(value)
}

type Cursor struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

type Options struct {
	Limit  int
	Cursor *Cursor
}

// Parse validates pagination parameters and allowed additional filters.
func Parse(
	query url.Values,
	extraFilters ...string,
) (Options, error) {
	options := Options{Limit: DefaultLimit}

	allowed := map[string]bool{
		"limit":  true,
		"cursor": true,
	}

	for _, field := range extraFilters {
		allowed[field] = true
	}

	for name, values := range query {
		if !allowed[name] ||
			len(values) != 1 ||
			values[0] == "" {
			return Options{}, ErrInvalid
		}
	}

	if query.Has("limit") {
		limit, err := strconv.Atoi(query.Get("limit"))

		if err != nil || limit < 1 || limit > MaxLimit {
			return Options{}, ErrInvalid
		}

		options.Limit = limit
	}

	if query.Has("cursor") {
		cursor, err := decode(query.Get("cursor"))

		if err != nil {
			return Options{}, ErrInvalid
		}

		options.Cursor = cursor
	}

	return options, nil
}

func Encode(cursor *Cursor) (*string, error) {
	if cursor == nil {
		return nil, nil
	}

	copy := *cursor
	copy.At = copy.At.UTC()

	data, err := json.Marshal(copy)
	if err != nil {
		return nil, ErrInvalid
	}

	value := base64.RawURLEncoding.EncodeToString(data)

	return &value, nil
}

func decode(value string) (*Cursor, error) {
	if len(value) > 512 {
		return nil, ErrInvalid
	}

	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, ErrInvalid
	}

	var cursor Cursor

	if err := json.Unmarshal(data, &cursor); err != nil {
		return nil, ErrInvalid
	}

	if cursor.At.IsZero() || !ValidUUID(cursor.ID) {
		return nil, ErrInvalid
	}

	cursor.At = cursor.At.UTC()

	return &cursor, nil
}
