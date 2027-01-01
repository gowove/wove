package contract

import (
	"errors"
	"fmt"
	"net/http"
)

// Stop is an explicit stop: an error page or a redirect, returned as an error by
// a loader or route middleware. It stops the page (decision 0021).
type Stop struct {
	// Status is the HTTP status code: 4xx or 5xx for an error page, 3xx for a
	// redirect.
	Status int
	// Message is shown on an error page.
	Message string
	// Location is the redirect target. Empty for an error page.
	Location string
}

func (s *Stop) Error() string {
	if s.IsRedirect() {
		return fmt.Sprintf("redirect %d to %s", s.Status, s.Location)
	}
	return fmt.Sprintf("error page %d: %s", s.Status, s.Message)
}

// IsRedirect reports whether the stop is a redirect.
func (s *Stop) IsRedirect() bool { return s.Location != "" }

// ErrorPage stops the page with an error page. An empty message uses the
// status code's standard text.
func ErrorPage(status int, message string) error {
	if message == "" {
		message = http.StatusText(status)
	}
	return &Stop{Status: status, Message: message}
}

// Redirect stops the page with a redirect to location. A status of 0 means 302
// Found.
func Redirect(location string, status int) error {
	if status == 0 {
		status = http.StatusFound
	}
	return &Stop{Status: status, Location: location}
}

// AsStop reports whether err is, or wraps, an explicit stop.
func AsStop(err error) (*Stop, bool) {
	var s *Stop
	if errors.As(err, &s) {
		return s, true
	}
	return nil, false
}

// StatusError is an ordinary error with an HTTP status and a message that's
// safe to show in production. A required loader that fails with one stops the
// page with that status (contracts/page.md).
type StatusError struct {
	Status int
	// Public is shown to visitors, also in production.
	Public string
	// Err is the underlying error; its text is only shown in development.
	Err error
}

func (e *StatusError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%d %s: %v", e.Status, e.Public, e.Err)
	}
	return fmt.Sprintf("%d %s", e.Status, e.Public)
}

func (e *StatusError) Unwrap() error { return e.Err }

// Errorf returns a StatusError with the given status and public message,
// wrapping err.
func Errorf(status int, public string, err error) error {
	return &StatusError{Status: status, Public: public, Err: err}
}

// ErrorStatus returns the HTTP status an ordinary error carries: the status of
// a StatusError it wraps, if that's a 4xx or 5xx status, or 500.
func ErrorStatus(err error) int {
	var s *StatusError
	if errors.As(err, &s) && s.Status >= 400 && s.Status <= 599 {
		return s.Status
	}
	return http.StatusInternalServerError
}

// PublicMessage returns the message about err that's safe to show visitors in
// production: a StatusError's public message, or the status code's standard
// text. In development, engines may show err.Error() instead.
func PublicMessage(err error) string {
	var s *StatusError
	if errors.As(err, &s) && s.Public != "" {
		return s.Public
	}
	return http.StatusText(ErrorStatus(err))
}
