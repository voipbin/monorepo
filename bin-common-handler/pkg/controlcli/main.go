// Package controlcli holds the helpers that the admin CLIs (cmd/*-control) of the services share:
// the validation of an input value and the JSON output of a result.
//
// The functions take the value of a flag as a string, so the package does not depend on the flag
// library of a CLI.
package controlcli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

// ResolveUUID parses the value of a required UUID input. The label names the input in the error
// messages. It returns uuid.Nil with an error when the value is empty or is not a UUID (the nil UUID
// text is not accepted either).
func ResolveUUID(value string, label string) (uuid.UUID, error) {
	if value == "" {
		return uuid.Nil, fmt.Errorf("%s is required", label)
	}

	res := uuid.FromStringOrNil(value)
	if res == uuid.Nil {
		return uuid.Nil, fmt.Errorf("invalid format for %s: '%s' is not a valid UUID", label, value)
	}

	return res, nil
}

// ResolveString returns the value of a required string input. The label names the input in the
// error message.
func ResolveString(value string, label string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("%s is required", label)
	}

	return value, nil
}

// PrintJSON writes the value to the standard output as JSON indented by two spaces, followed by a
// newline. Nothing is written when the value can not be encoded.
func PrintJSON(v any) error {
	return PrintJSONTo(os.Stdout, v)
}

// PrintJSONTo writes the value to the writer as JSON indented by two spaces, followed by a newline.
// Nothing is written when the value can not be encoded.
func PrintJSONTo(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errors.Wrap(err, "failed to marshal JSON")
	}

	_, _ = fmt.Fprintln(w, string(data))
	return nil
}
