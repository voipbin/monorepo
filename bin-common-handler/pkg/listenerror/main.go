// Package listenerror maps an error returned by a business handler to the sock.Response that a
// listenhandler answers with.
package listenerror

import (
	"encoding/json"
	stderrors "errors"
	"net/http"

	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
)

type config struct {
	statusFor []statusFor
	jsonBody  bool
}

type statusFor struct {
	target error
	status int
}

// Option changes how Response builds the response.
type Option func(*config)

// WithStatusFor answers status when the error matches target (errors.Is). It is checked after the
// not found error, in the order the options are given.
func WithStatusFor(target error, status int) Option {
	return func(c *config) {
		c.statusFor = append(c.statusFor, statusFor{target: target, status: status})
	}
}

// WithJSONBody makes the responses that carry only a status code (everything except a typed
// error) have the JSON content type and the empty JSON object as the body.
func WithJSONBody() Option {
	return func(c *config) {
		c.jsonBody = true
	}
}

// Response maps err to a response.
//
// Order: nil error is a 500 with a warning. A typed *cerrors.VoipbinError is encoded with
// cerrors.ToResponse, and a failure of the encoding is a 500. An error that matches notFound is a
// 404. Then the WithStatusFor options in order. Anything else is a 500.
func Response(err error, notFound error, opts ...Option) *sock.Response {
	c := &config{}
	for _, opt := range opts {
		opt(c)
	}

	if err == nil {
		logrus.WithField("func", "Response").Warn("Response called with nil error. This is likely a caller bug. Returning 500.")
		return c.simple(http.StatusInternalServerError)
	}

	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) {
		resp, e := cerrors.ToResponse(ve)
		if e == nil {
			return resp
		}
		logrus.WithField("func", "Response").Errorf("cerrors.ToResponse failed for typed VoipbinError: %v", e)
		return c.simple(http.StatusInternalServerError)
	}

	if notFound != nil && stderrors.Is(err, notFound) {
		return c.simple(http.StatusNotFound)
	}

	for _, s := range c.statusFor {
		if stderrors.Is(err, s.target) {
			return c.simple(s.status)
		}
	}

	return c.simple(http.StatusInternalServerError)
}

func (c *config) simple(code int) *sock.Response {
	res := &sock.Response{
		StatusCode: code,
	}
	if c.jsonBody {
		res.DataType = "application/json"
		res.Data = json.RawMessage("{}")
	}
	return res
}
