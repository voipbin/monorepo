package requesthandler

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

// sentRequest is what one RPC method puts on the wire.
type sentRequest struct {
	queue   string
	request sock.Request
	timeout time.Duration
}

// sampleValue returns a non-zero value of the type, so that a method that drops or swaps an argument
// gives a different request.
func sampleValue(t reflect.Type, seed int) reflect.Value {
	v := reflect.New(t).Elem()

	switch {
	case t == reflect.TypeOf(uuid.UUID{}):
		v.Set(reflect.ValueOf(uuid.UUID{byte(seed), 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}))
		return v
	case t == reflect.TypeOf(time.Time{}):
		v.Set(reflect.ValueOf(time.Date(2026, 1, seed, 0, 0, 0, 0, time.UTC)))
		return v
	}

	switch t.Kind() {
	case reflect.String:
		v.SetString(fmt.Sprintf("value-%d", seed))
	case reflect.Int, reflect.Int64, reflect.Int32:
		v.SetInt(int64(seed))
	case reflect.Uint, reflect.Uint64, reflect.Uint32:
		v.SetUint(uint64(seed))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(t, 1, 1))
		v.Index(0).Set(sampleValue(t.Elem(), seed))
	case reflect.Map:
		v.Set(reflect.MakeMap(t))
		v.SetMapIndex(sampleValue(t.Key(), seed), sampleValue(t.Elem(), seed+1))
	case reflect.Pointer:
		v.Set(reflect.New(t.Elem()))
		v.Elem().Set(sampleValue(t.Elem(), seed))
	case reflect.Interface:
		v.Set(reflect.ValueOf(fmt.Sprintf("value-%d", seed)))
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if t.Field(i).IsExported() {
				v.Field(i).Set(sampleValue(t.Field(i).Type, seed+i))
			}
		}
	}

	return v
}

func capture(t *testing.T, name string) sentRequest {
	t.Helper()

	mc := gomock.NewController(t)
	mockSock := sockhandler.NewMockSockHandler(mc)
	h := &requestHandler{sock: mockSock}

	res := sentRequest{}
	mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, queue string, req *sock.Request) (*sock.Response, error) {
			deadline, ok := ctx.Deadline()
			if ok {
				res.timeout = time.Until(deadline).Round(time.Second)
			}
			res.queue = queue
			res.request = *req

			return &sock.Response{StatusCode: 500}, nil
		})

	method := reflect.ValueOf(h).MethodByName(name)
	args := []reflect.Value{reflect.ValueOf(context.Background())}
	for i := 1; i < method.Type().NumIn(); i++ {
		args = append(args, sampleValue(method.Type().In(i), i))
	}
	method.Call(args)

	return res
}

// Test_PoppyV1_matchesWebchatV1Poppy: bin-poppy-manager serves the requests bin-webchat-manager serves,
// so both clients must send the same request, on their own queue, while both exist.
func Test_PoppyV1_matchesWebchatV1Poppy(t *testing.T) {
	typ := reflect.TypeOf(&requestHandler{})

	count := 0
	for i := 0; i < typ.NumMethod(); i++ {
		old := typ.Method(i).Name
		if !strings.HasPrefix(old, "WebchatV1Poppy") {
			continue
		}
		count++

		name := "PoppyV1" + strings.TrimPrefix(old, "WebchatV1")
		t.Run(name, func(t *testing.T) {
			method, ok := typ.MethodByName(name)
			if !ok {
				t.Fatalf("the method %s has no pair %s", old, name)
			}
			if method.Type.NumIn() != typ.Method(i).Type.NumIn() {
				t.Fatalf("different number of arguments")
			}

			expect := capture(t, old)
			got := capture(t, name)

			if expect.queue != "bin-manager.webchat-manager.request" || got.queue != "bin-manager.poppy-manager.request" {
				t.Errorf("Wrong queues. old: %s, new: %s", expect.queue, got.queue)
			}
			if expect.request.URI != got.request.URI || expect.request.Method != got.request.Method ||
				expect.request.DataType != got.request.DataType || string(expect.request.Data) != string(got.request.Data) {
				t.Errorf("Wrong request.\nold: %+v %s\nnew: %+v %s", expect.request, expect.request.Data, got.request, got.request.Data)
			}
			if expect.timeout != got.timeout {
				t.Errorf("Wrong timeout. old: %v, new: %v", expect.timeout, got.timeout)
			}
		})
	}

	if count != 24 {
		t.Errorf("Wrong number of operations. expect: 24, got: %d", count)
	}
}
