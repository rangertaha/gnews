// SPDX-License-Identifier: MIT

package store

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// UTCTime is a time kept as RFC 3339 UTC text with seconds,
// "2026-12-16T05:40:12Z": the format shared with newspaper-rs, and one
// that sorts and compares correctly as text.
type UTCTime struct{ time.Time }

// UTCLayout is how a UTCTime is written.
const UTCLayout = "2006-01-02T15:04:05Z"

// Value writes t as UTC text, or NULL for the zero time.
func (t UTCTime) Value() (driver.Value, error) {
	if t.IsZero() {
		return nil, nil
	}
	return t.UTC().Format(UTCLayout), nil
}

// Scan reads a UTCTime written by Value (or any RFC 3339 time).
func (t *UTCTime) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		t.Time = time.Time{}
	case time.Time:
		t.Time = x.UTC()
	case string:
		return t.parse(x)
	case []byte:
		return t.parse(string(x))
	default:
		return fmt.Errorf("store: cannot read %T as a time", v)
	}
	return nil
}

func (t *UTCTime) parse(s string) error {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05"} {
		if p, err := time.Parse(layout, s); err == nil {
			t.Time = p.UTC()
			return nil
		}
	}
	return fmt.Errorf("store: bad time %q", s)
}

// MarshalJSON writes the time like Value, or null.
func (t UTCTime) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(t.UTC().Format(UTCLayout))
}

// UnmarshalJSON reads an RFC 3339 time or null.
func (t *UTCTime) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		t.Time = time.Time{}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	return t.parse(s)
}
