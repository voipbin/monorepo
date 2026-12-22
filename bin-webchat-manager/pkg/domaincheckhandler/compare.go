package domaincheckhandler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
)

const maxDocumentDepth = 32

var errNotComparable = errors.New("the document can not be compared")

// signInMembers are the members of "auth" of poppy.json that follow the sign-in settings. They are not
// compared: a published document that is older than a change of the settings keeps a configuration
// served. What a sign-in allows is decided by the stored settings, never by the published document.
var signInMembers = []string{"disabled", "scopes", "scope_hints"}

// documentsEqual returns true if the body and the expected document are the same JSON object,
// apart from the sign-in members when the expected document has an "auth" object.
// Key order and white space do not matter. Any other extra field, a different value and a repeated key do.
func documentsEqual(body []byte, expected []byte) bool {
	got, err := parseDocument(body)
	if err != nil {
		return false
	}

	want, err := parseDocument(expected)
	if err != nil {
		return false
	}

	if wantAuth, ok := want["auth"].(map[string]any); ok {
		gotAuth, ok := got["auth"].(map[string]any)
		if !ok {
			return false
		}
		for _, member := range signInMembers {
			delete(wantAuth, member)
			delete(gotAuth, member)
		}
	}

	return reflect.DeepEqual(got, want)
}

// parseDocument parses a JSON object. It rejects a byte order mark, data after the object, a value that is
// not an object and a key that is repeated in any object (encoding/json alone keeps the last one silently).
// Numbers keep their text (json.Number).
func parseDocument(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()

	v, err := readValue(dec, 0)
	if err != nil {
		return nil, err
	}

	res, ok := v.(map[string]any)
	if !ok {
		return nil, errNotComparable
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errNotComparable
	}

	return res, nil
}

// readValue reads the next JSON value from the token stream.
func readValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDocumentDepth {
		return nil, errNotComparable
	}

	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}

	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}

	switch delim {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyTok.(string)
			if !ok {
				return nil, errNotComparable
			}
			if _, repeated := obj[key]; repeated {
				return nil, errNotComparable
			}

			val, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		if _, err := dec.Token(); err != nil { // the closing brace
			return nil, err
		}
		return obj, nil

	case '[':
		arr := []any{}
		for dec.More() {
			val, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		if _, err := dec.Token(); err != nil { // the closing bracket
			return nil, err
		}
		return arr, nil
	}

	return nil, errNotComparable
}
