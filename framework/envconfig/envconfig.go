// Package envconfig holds the small helpers that the generated config loader
// (decision 0057) calls to parse environment variables into config fields.
// The loader itself is generated from the app's config struct, so no
// reflection runs at startup (decisions 0003 and 0023).
package envconfig

import (
	"encoding"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// String sets a string field.
func String[T ~string](f *T, v string) error {
	*f = T(v)
	return nil
}

// Bool sets a boolean field from "true", "false", "1", "0" and the other
// forms strconv.ParseBool accepts.
func Bool[T ~bool](f *T, v string) error {
	b, err := strconv.ParseBool(v)
	if err != nil {
		return errors.New("isn't true or false")
	}
	*f = T(b)
	return nil
}

// Int sets a signed integer field of bits bits.
func Int[T ~int | ~int8 | ~int16 | ~int32 | ~int64](f *T, v string, bits int) error {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, bits)
	if err != nil {
		return fmt.Errorf("isn't a whole number that fits in %d bits", bits)
	}
	*f = T(n)
	return nil
}

// Uint sets an unsigned integer field of bits bits.
func Uint[T ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64](f *T, v string, bits int) error {
	n, err := strconv.ParseUint(strings.TrimSpace(v), 10, bits)
	if err != nil {
		return fmt.Errorf("isn't a positive whole number that fits in %d bits", bits)
	}
	*f = T(n)
	return nil
}

// Float sets a floating-point field of bits bits.
func Float[T ~float32 | ~float64](f *T, v string, bits int) error {
	n, err := strconv.ParseFloat(strings.TrimSpace(v), bits)
	if err != nil {
		return errors.New("isn't a number")
	}
	*f = T(n)
	return nil
}

// Duration sets a time.Duration field, written like "1m30s".
func Duration(f *time.Duration, v string) error {
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return errors.New(`isn't a duration, such as "30s" or "1m30s"`)
	}
	*f = d
	return nil
}

// Strings sets a []string field from comma-separated values. An empty value
// gives an empty list.
func Strings[T ~string](f *[]T, v string) error {
	*f = nil
	if strings.TrimSpace(v) == "" {
		return nil
	}
	for _, s := range strings.Split(v, ",") {
		*f = append(*f, T(strings.TrimSpace(s)))
	}
	return nil
}

// Text sets a field whose type reads itself from text, such as time.Time or
// netip.Addr.
func Text(f encoding.TextUnmarshaler, v string) error {
	return f.UnmarshalText([]byte(v))
}

// Zero says whether v is its type's zero value.
func Zero[T comparable](v T) bool {
	var zero T
	return v == zero
}

// Empty says whether a list is empty.
func Empty[T any](v []T) bool { return len(v) == 0 }

// Invalid is the error for a value that can't be read.
func Invalid(field, variable, value string, err error) error {
	return fmt.Errorf("config field %s: %s=%q %v", field, variable, value, err)
}

// Missing is the error for a required field without a value.
func Missing(field, variable string) error {
	return fmt.Errorf("config field %s is required: set %s", field, variable)
}

// SecretDefault is the error for a secret that has a default in code.
func SecretDefault(field, variable string) error {
	return fmt.Errorf("config field %s is a secret, so it can't have a default in config.Default(): set %s instead", field, variable)
}
