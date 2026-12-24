package poppyintegration

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
)

var (
	regUUIDAny = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	regTime    = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}[T ][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z?`)
	regOpaque  = regexp.MustCompile(`^([A-Za-z0-9._~+/=-]{20,}|[A-Z0-9]{4}-[A-Z0-9]{4})$`)
)

// normalize replaces the values that differ between two runs of the same operations.
func normalize(v any) any {
	switch value := v.(type) {
	case map[string]any:
		for k := range value {
			value[k] = normalize(value[k])
		}
	case []any:
		for i := range value {
			value[i] = normalize(value[i])
		}
	case string:
		if regOpaque.MatchString(value) && !regUUIDAny.MatchString(value) {
			return "<opaque>"
		}
		return regTime.ReplaceAllString(regUUIDAny.ReplaceAllString(value, "<uuid>"), "<time>")
	}

	return v
}

// operations calls the RPC methods of one client, PoppyV1 or WebchatV1, by name and records what comes back.
type operations struct {
	t      *testing.T
	client requesthandler.RequestHandler
	prefix string

	called     map[string]bool
	transcript []string
	failed     []string
}

// call runs the operation and returns its result as JSON. The arguments are converted to the parameter
// types of the method through JSON, so one script serves the types of both services.
func (o *operations) call(name string, args ...any) map[string]any {
	o.t.Helper()

	method := reflect.ValueOf(o.client).MethodByName(o.prefix + name)
	if !method.IsValid() {
		o.t.Fatalf("no method %s%s", o.prefix, name)
	}
	o.called[name] = true

	in := []reflect.Value{reflect.ValueOf(context.Background())}
	for i, arg := range args {
		param := reflect.New(method.Type().In(i + 1))
		if err := jsonCopy(arg, param.Interface()); err != nil {
			o.t.Fatalf("could not convert the argument %d of %s. err: %v", i, name, err)
		}
		in = append(in, param.Elem())
	}

	out := method.Call(in)

	record := name + ": "
	var res map[string]any
	if errCall, _ := out[len(out)-1].Interface().(error); errCall != nil {
		o.failed = append(o.failed, name)
		var typed *cerrors.VoipbinError
		if errors.As(errCall, &typed) {
			record += "error " + string(typed.Status) + " " + typed.Reason
		} else {
			record += "untyped error"
		}
	} else if len(out) == 2 {
		raw, err := json.Marshal(out[0].Interface())
		if err != nil {
			o.t.Fatalf("could not marshal the result of %s. err: %v", name, err)
		}

		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			o.t.Fatalf("could not read the result of %s. err: %v", name, err)
		}
		res, _ = value.(map[string]any)

		var copied any
		_ = json.Unmarshal(raw, &copied)
		normalized, _ := json.Marshal(normalize(copied))
		record += string(normalized)
	} else {
		record += "ok"
	}
	o.transcript = append(o.transcript, record)

	return res
}

// script runs every operation once, and some of them in a failing way.
func (o *operations) script() {
	o.t.Helper()

	customerID := uuid.FromStringOrNil("0b9d1c3e-5f70-4182-93a4-b5c6d7e8f901")
	const (
		phone  = "+15555200001"
		source = "+15555200002"
		client = "https://localhost/agent.json"
	)
	challengeSum := sha256.Sum256([]byte(codeVerifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])
	scopes := []string{scopeRead}

	p := o.call("PoppyCreate", customerID, "Acme", "Acme Inc", "Support", []string{domain}, uuid.Nil, uuid.Nil)
	if p == nil {
		o.t.Fatalf("could not create the configuration. %v", o.transcript)
	}
	id := uuid.FromStringOrNil(p["id"].(string))

	personal := true
	change := map[string]any{
		"Enabled":      true,
		"SourceNumber": source,
		"Scopes": []wcpoppy.Scope{{
			Name: scopeRead, Description: "Read orders", Risk: wcpoppy.ScopeRiskLow,
			ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesNone, PersonalData: &personal},
		}},
	}
	o.call("PoppyUpdate", customerID, id, "Acme 2", "Acme Inc", "Support", []string{domain}, uuid.Nil, uuid.Nil, nil, nil, change)
	o.call("PoppyDomainCheck", customerID, id)
	o.call("PoppyGet", customerID, id)
	o.call("PoppyGetFresh", customerID, id)
	o.call("PoppyList", "", 10, map[string]any{"customer_id": customerID, "deleted": false})
	o.call("PoppyDocumentsGenerate", customerID, id, domain)
	o.call("PoppyPublicDocuments", id, domain)
	o.call("PoppyPublicState", id)

	o.call("PoppyKeyList", id)
	o.call("PoppyTokenSign", id, map[string]any{"sub": "user", "exp": time.Now().Add(time.Hour).Unix()})
	o.call("PoppySigningKeyRotate", customerID, id, false)

	code := o.call("PoppyAuthorizationCodeCreate", id, client, phone, scopes, redirectURI, challenge)
	if code == nil {
		o.t.Fatalf("could not create a code. %v", o.transcript)
	}
	grant := o.call("PoppyAuthorizationCodeRedeem", id, code["code"], client, redirectURI, codeVerifier)
	rotated := o.call("PoppyRefreshTokenRotate", id, grant["refresh_token"], client, nil)
	o.call("PoppyGrantGet", id, code["grant_id"])
	o.call("PoppyRefreshTokenRevoke", id, rotated["refresh_token"], client)
	o.call("PoppyGrantGet", id, code["grant_id"])

	device := o.call("PoppyDeviceCodeCreate", id, client, scopes)
	o.call("PoppyDeviceCodeLookup", id, device["user_code"])
	o.call("PoppyDeviceCodeApprove", id, device["user_code"], phone, scopes)
	o.call("PoppyDeviceCodePoll", id, device["device_code"], client)
	declined := o.call("PoppyDeviceCodeCreate", id, client, scopes)
	o.call("PoppyDeviceCodeDeny", id, declined["user_code"])

	o.call("PoppyGrantsRevoke", customerID, id)
	o.call("PoppyGet", uuid.FromStringOrNil("1c0e2d4f-6081-4293-a4b5-c6d7e8f90a12"), id)
	o.call("PoppyDelete", customerID, id)
	o.call("PoppyPublicState", id)
}

// Test_contract_newOperationsAnswerLikeTheOldOnes sends every operation to bin-webchat-manager through
// the old client methods and to bin-poppy-manager through the new ones, on the new queue.
func Test_contract_newOperationsAnswerLikeTheOldOnes(t *testing.T) {
	onlyOnce(t)

	theBus.reset()
	theBus.serve(t, webchatStorage.start(t, newDatabase(t, webchatStorage.schemaDir), miniredis.RunT(t).Addr(), func() bool { return true }), commonoutline.QueueNameWebchatRequest)
	theBus.serve(t, poppyStorage.start(t, newDatabase(t, poppyStorage.schemaDir), miniredis.RunT(t).Addr(), func() bool { return true }), commonoutline.QueueNamePoppyRequest)

	old := &operations{t: t, client: newRPCClient(), prefix: "WebchatV1", called: map[string]bool{}}
	old.script()
	moved := &operations{t: t, client: newRPCClient(), prefix: "PoppyV1", called: map[string]bool{}}
	moved.script()

	// only the calls meant to fail did: a script that fails early would compare two errors
	for _, o := range []*operations{old, moved} {
		if expect := []string{"PoppyGrantGet", "PoppyGet", "PoppyPublicState"}; !slices.Equal(o.failed, expect) {
			t.Errorf("Wrong failing operations. client: %s, expect: %v, got: %v\n%v", o.prefix, expect, o.failed, o.transcript)
		}
	}
	if len(moved.called) != 24 {
		t.Errorf("Wrong number of operations. expect: 24, got: %d", len(moved.called))
	}
	if len(old.transcript) != len(moved.transcript) {
		t.Fatalf("different transcripts.\nold: %v\nnew: %v", old.transcript, moved.transcript)
	}
	for i := range old.transcript {
		if old.transcript[i] != moved.transcript[i] {
			t.Errorf("Wrong match.\nold: %s\nnew: %s", old.transcript[i], moved.transcript[i])
		}
	}
	if len(theBus.unexpected) > 0 {
		t.Errorf("unexpected requests: %v", theBus.unexpected)
	}
	if testing.Verbose() {
		for _, line := range moved.transcript {
			t.Log(line)
		}
	}
}
