package page

import (
	"net/url"
	"testing"
	"time"
)

func TestCursorRoundTrip(t *testing.T) {
	original := &Cursor{
		At: time.Date(
			2026, 12, 28, 10, 30, 0,
			123456789,
			time.UTC,
		),
		ID: "00000000-0000-4000-8000-000000000001",
	}

	encoded, err := Encode(original)

	if err != nil || encoded == nil {
		t.Fatal("could not encode cursor")
	}

	options, err := Parse(url.Values{
		"limit":  {"10"},
		"cursor": {*encoded},
	})

	if err != nil {
		t.Fatal(err)
	}

	if options.Limit != 10 ||
		options.Cursor.ID != original.ID ||
		!options.Cursor.At.Equal(original.At) {
		t.Fatal("cursor round trip lost information")
	}
}

func TestInvalidPagination(t *testing.T) {
	cases := []string{
		"limit=0",
		"limit=51",
		"limit=abc",
		"limit=",
		"limit=1&limit=2",
		"cursor=invalid",
		"unknown=value",
	}

	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			query, err := url.ParseQuery(raw)

			if err != nil {
				t.Fatal(err)
			}

			if _, err := Parse(query); err == nil {
				t.Fatal("expected invalid pagination")
			}
		})
	}
}
