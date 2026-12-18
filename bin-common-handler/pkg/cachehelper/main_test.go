package cachehelper

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakeStringResult struct {
	val string
	err error
}

func (r fakeStringResult) Result() (string, error) { return r.val, r.err }

type fakeErrResult struct {
	err error
}

func (r fakeErrResult) Err() error { return r.err }

type fakeSetCall struct {
	key   string
	value interface{}
	ttl   time.Duration
}

// fakeClient is a client that has the methods of a Redis client with local result types.
type fakeClient struct {
	getResult  fakeStringResult
	setErr     error
	delErr     error
	pingResult fakeStringResult

	getKeys  []string
	setCalls []fakeSetCall
	delKeys  [][]string
	pings    int
}

func (c *fakeClient) Get(ctx context.Context, key string) fakeStringResult {
	c.getKeys = append(c.getKeys, key)
	return c.getResult
}

func (c *fakeClient) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) fakeErrResult {
	c.setCalls = append(c.setCalls, fakeSetCall{key: key, value: value, ttl: expiration})
	return fakeErrResult{err: c.setErr}
}

func (c *fakeClient) Del(ctx context.Context, keys ...string) fakeErrResult {
	c.delKeys = append(c.delKeys, keys)
	return fakeErrResult{err: c.delErr}
}

func (c *fakeClient) Ping(ctx context.Context) fakeStringResult {
	c.pings++
	return c.pingResult
}

type testData struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var errNotFoundSentinel = errors.New("sentinel not found")

func Test_GetSerialize(t *testing.T) {
	tests := []struct {
		name string

		result fakeStringResult
		target interface{}

		expectErr    error
		expectAnyErr bool
		expectRes    interface{}
	}{
		{
			name:      "normal",
			result:    fakeStringResult{val: `{"id":"a","name":"b"}`},
			target:    &testData{},
			expectRes: &testData{ID: "a", Name: "b"},
		},
		{
			name:      "client error is returned as is",
			result:    fakeStringResult{err: errNotFoundSentinel},
			target:    &testData{},
			expectErr: errNotFoundSentinel,
			expectRes: &testData{},
		},
		{
			name:         "invalid json",
			result:       fakeStringResult{val: `{`},
			target:       &testData{},
			expectAnyErr: true,
			expectRes:    &testData{},
		},
		{
			name:      "target given as interface holding a pointer is filled",
			result:    fakeStringResult{val: `{"id":"a"}`},
			target:    interface{}(&testData{}),
			expectRes: &testData{ID: "a"},
		},
		{
			name:      "nil target is decoded into nothing without an error",
			result:    fakeStringResult{val: `{"id":"a"}`},
			target:    nil,
			expectRes: nil,
		},
		{
			name:      "non pointer target is decoded into nothing without an error",
			result:    fakeStringResult{val: `{"id":"a"}`},
			target:    testData{},
			expectRes: testData{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeClient{getResult: tt.result}

			err := GetSerialize(context.Background(), c, "key", tt.target)
			if tt.expectErr != nil {
				if err != tt.expectErr {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			} else if tt.expectAnyErr {
				if err == nil {
					t.Errorf("Wrong match. expect: error, got: nil")
				}
			} else if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.target, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, tt.target)
			}
			if !reflect.DeepEqual(c.getKeys, []string{"key"}) {
				t.Errorf("Wrong key. got: %v", c.getKeys)
			}
		})
	}
}

func Test_SetSerialize(t *testing.T) {
	tests := []struct {
		name string

		data   interface{}
		ttl    time.Duration
		setErr error

		expectErr   error
		expectCalls []fakeSetCall
	}{
		{
			name:        "24 hours",
			data:        &testData{ID: "a", Name: "b"},
			ttl:         24 * time.Hour,
			expectCalls: []fakeSetCall{{key: "key", value: []byte(`{"id":"a","name":"b"}`), ttl: 24 * time.Hour}},
		},
		{
			name:        "3 minutes",
			data:        &testData{ID: "a"},
			ttl:         3 * time.Minute,
			expectCalls: []fakeSetCall{{key: "key", value: []byte(`{"id":"a","name":""}`), ttl: 3 * time.Minute}},
		},
		{
			name:        "zero ttl is passed as is",
			data:        testData{},
			ttl:         0,
			expectCalls: []fakeSetCall{{key: "key", value: []byte(`{"id":"","name":""}`), ttl: 0}},
		},
		{
			name:        "client error is returned as is",
			data:        &testData{},
			ttl:         time.Hour,
			setErr:      errNotFoundSentinel,
			expectErr:   errNotFoundSentinel,
			expectCalls: []fakeSetCall{{key: "key", value: []byte(`{"id":"","name":""}`), ttl: time.Hour}},
		},
		{
			name:        "marshal error does not call the client",
			data:        make(chan int),
			ttl:         time.Hour,
			expectErr:   errMarshal,
			expectCalls: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeClient{setErr: tt.setErr}

			err := SetSerialize(context.Background(), c, "key", tt.data, tt.ttl)
			switch {
			case tt.expectErr == errMarshal:
				if err == nil {
					t.Errorf("Wrong match. expect: marshal error, got: nil")
				}
			case tt.expectErr != nil:
				if err != tt.expectErr {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			default:
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			}

			if !reflect.DeepEqual(c.setCalls, tt.expectCalls) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectCalls, c.setCalls)
			}
		})
	}
}

// errMarshal marks the test case that expects any marshal error.
var errMarshal = errors.New("marshal error marker")

func Test_DelSerialize(t *testing.T) {
	tests := []struct {
		name string

		delErr error

		expectErr error
	}{
		{name: "normal"},
		{name: "client error is returned as is", delErr: errNotFoundSentinel, expectErr: errNotFoundSentinel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeClient{delErr: tt.delErr}

			err := DelSerialize(context.Background(), c, "key")
			if err != tt.expectErr {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if !reflect.DeepEqual(c.delKeys, [][]string{{"key"}}) {
				t.Errorf("Wrong keys. got: %v", c.delKeys)
			}
		})
	}
}

func Test_Ping(t *testing.T) {
	tests := []struct {
		name string

		result fakeStringResult

		expectErr error
	}{
		{name: "normal", result: fakeStringResult{val: "PONG"}},
		{name: "client error is returned as is", result: fakeStringResult{err: errNotFoundSentinel}, expectErr: errNotFoundSentinel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeClient{pingResult: tt.result}

			err := Ping(context.Background(), c)
			if err != tt.expectErr {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if c.pings != 1 {
				t.Errorf("Wrong ping count. got: %d", c.pings)
			}
		})
	}
}
