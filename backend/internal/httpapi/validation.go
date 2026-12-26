package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/musicbox/hlmb/backend/internal/user"
)

const maxJSONBodyBytes = 1 << 20 // 1 MiB

var ErrValidation = errors.New("validation error")

// decodeJSON strictly decodes a JSON request body into dst.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return fmt.Errorf("%w: request body too large", ErrValidation)
		}
		return fmt.Errorf("%w: invalid JSON: %v", ErrValidation, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("%w: unexpected trailing data", ErrValidation)
	}
	return nil
}

func cleanValidationMessage(err error) string {
	if err == nil {
		return "invalid request"
	}
	msg := err.Error()
	for _, prefix := range []string{
		ErrValidation.Error() + ": ",
		ErrValidation.Error() + "\n",
		"validation_error: ",
	} {
		msg = strings.TrimPrefix(msg, prefix)
	}
	// Also trim a trailing line-joined validation marker if present.
	msg = strings.ReplaceAll(msg, ErrValidation.Error()+"\n", "")
	return msg
}

func writeValidationError(w http.ResponseWriter, err error) {
	writeError(w, http.StatusBadRequest, "validation_error", cleanValidationMessage(err))
}

func wrapValidation(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrValidation, fmt.Sprintf(format, args...))
}

func validateSettings(raw json.RawMessage) error {
	if err := user.ValidateSettings(raw); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	return nil
}

func validateMaxLen(field, value string, max int) error {
	if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return wrapValidation("%s must be valid UTF-8 without NUL bytes", field)
	}
	if utf8.RuneCountInString(value) > max {
		return wrapValidation("%s must be at most %d characters", field, max)
	}
	return nil
}
