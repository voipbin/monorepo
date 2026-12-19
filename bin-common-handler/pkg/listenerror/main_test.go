package listenerror

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/pkg/errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
)

var (
	errNotFound   = stderrors.New("record not found")
	errInvalidArg = stderrors.New("invalid argument")
)

func newTyped(t *testing.T) *cerrors.VoipbinError {
	t.Helper()
	return &cerrors.VoipbinError{Status: cerrors.StatusFailedPrecondition, Reason: "TEST", Domain: "test", Message: "typed"}
}

func Test_Response(t *testing.T) {
	typed := newTyped(t)
	typedResp, err := cerrors.ToResponse(typed)
	if err != nil {
		t.Fatalf("could not build the expected typed response: %v", err)
	}

	// a typed error whose json encoding fails
	unmarshalable := &cerrors.VoipbinError{
		Status:  cerrors.StatusFailedPrecondition,
		Details: []map[string]any{{"bad": make(chan int)}},
	}

	tests := []struct {
		name string

		err      error
		notFound error
		opts     []Option

		expect *sock.Response
	}{
		{
			name:     "nil error",
			err:      nil,
			notFound: errNotFound,
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError},
		},
		{
			name:     "typed error",
			err:      typed,
			notFound: errNotFound,
			expect:   typedResp,
		},
		{
			name:     "wrapped typed error",
			err:      fmt.Errorf("wrapped: %w", typed),
			notFound: errNotFound,
			expect:   typedResp,
		},
		{
			name:     "typed error is not changed by the json body option",
			err:      typed,
			notFound: errNotFound,
			opts:     []Option{WithJSONBody()},
			expect:   typedResp,
		},
		{
			name:     "typed error that fails to encode is 500 even if it wraps the not found error",
			err:      &wrapBoth{typed: unmarshalable, other: errNotFound},
			notFound: errNotFound,
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError},
		},
		{
			name:     "not found",
			err:      errNotFound,
			notFound: errNotFound,
			expect:   &sock.Response{StatusCode: http.StatusNotFound},
		},
		{
			name:     "wrapped not found with pkg errors",
			err:      errors.Wrap(errNotFound, "could not get"),
			notFound: errNotFound,
			expect:   &sock.Response{StatusCode: http.StatusNotFound},
		},
		{
			name:     "extra mapping",
			err:      fmt.Errorf("wrapped: %w", errInvalidArg),
			notFound: errNotFound,
			opts:     []Option{WithStatusFor(errInvalidArg, http.StatusBadRequest)},
			expect:   &sock.Response{StatusCode: http.StatusBadRequest},
		},
		{
			name:     "not found wins over an extra mapping",
			err:      &wrapBoth{other: errNotFound, other2: errInvalidArg},
			notFound: errNotFound,
			opts:     []Option{WithStatusFor(errInvalidArg, http.StatusBadRequest)},
			expect:   &sock.Response{StatusCode: http.StatusNotFound},
		},
		{
			name:     "first matching extra mapping wins",
			err:      &wrapBoth{other: errInvalidArg, other2: errNotFound},
			notFound: stderrors.New("another not found"),
			opts: []Option{
				WithStatusFor(errNotFound, http.StatusConflict),
				WithStatusFor(errInvalidArg, http.StatusBadRequest),
			},
			expect: &sock.Response{StatusCode: http.StatusConflict},
		},
		{
			name:     "unknown error",
			err:      stderrors.New("connection refused"),
			notFound: errNotFound,
			opts:     []Option{WithStatusFor(errInvalidArg, http.StatusBadRequest)},
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError},
		},
		{
			name:     "nil not found sentinel does not match",
			err:      stderrors.New("some error"),
			notFound: nil,
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError},
		},
		{
			name:     "json body: nil error",
			err:      nil,
			notFound: errNotFound,
			opts:     []Option{WithJSONBody()},
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError, DataType: "application/json", Data: []byte("{}")},
		},
		{
			name:     "json body: not found",
			err:      errNotFound,
			notFound: errNotFound,
			opts:     []Option{WithJSONBody()},
			expect:   &sock.Response{StatusCode: http.StatusNotFound, DataType: "application/json", Data: []byte("{}")},
		},
		{
			name:     "json body: unknown error",
			err:      stderrors.New("boom"),
			notFound: errNotFound,
			opts:     []Option{WithJSONBody()},
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError, DataType: "application/json", Data: []byte("{}")},
		},
		{
			name:     "json body: failed typed encoding",
			err:      unmarshalable,
			notFound: errNotFound,
			opts:     []Option{WithJSONBody()},
			expect:   &sock.Response{StatusCode: http.StatusInternalServerError, DataType: "application/json", Data: []byte("{}")},
		},
		{
			name:     "json body with an extra mapping",
			err:      errInvalidArg,
			notFound: errNotFound,
			opts:     []Option{WithJSONBody(), WithStatusFor(errInvalidArg, http.StatusBadRequest)},
			expect:   &sock.Response{StatusCode: http.StatusBadRequest, DataType: "application/json", Data: []byte("{}")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Response(tt.err, tt.notFound, tt.opts...)
			if !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", tt.expect, res)
			}
		})
	}
}

// wrapBoth is an error that matches every error it holds through errors.Is and errors.As.
type wrapBoth struct {
	typed  *cerrors.VoipbinError
	other  error
	other2 error
}

func (w *wrapBoth) Error() string { return "wrapBoth" }

func (w *wrapBoth) Unwrap() []error {
	res := []error{}
	if w.typed != nil {
		res = append(res, w.typed)
	}
	if w.other != nil {
		res = append(res, w.other)
	}
	if w.other2 != nil {
		res = append(res, w.other2)
	}
	return res
}
