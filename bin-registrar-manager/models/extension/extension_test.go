package extension

import (
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/eventtopic"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-registrar-manager/models/sipauth"
)

// Extension carries an explicit subscription address on the global topic exchange
// (VOIP-1419). The assertion pins the POINTER type: the event data reaches notifyhandler as a
// pointer. PublishEvent and PublishWebhookEvent require eventtopic.SubscriptionIdentifier, so a
// VALUE of this pointer-receiver type does not compile at the publish site.
var _ eventtopic.SubscriptionIdentifier = (*Extension)(nil)

// TestExtensionEventSubscriptionID pins the subscription address to the extension's OWN id,
// mutation-checked against the most plausible wrong answer (the customer id): change the
// method to return any other field and this test fails.
func TestExtensionEventSubscriptionID(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	customerID := uuid.Must(uuid.NewV4())

	ext := &Extension{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
	}

	res := ext.EventSubscriptionID()
	if res != id.String() {
		t.Errorf("Wrong match. expect: %s, got: %s", id.String(), res)
	}
	if res == customerID.String() {
		t.Errorf("Extension must not be addressed by its customer id. got: %s", res)
	}
}

func TestExtensionStruct(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	customerID := uuid.Must(uuid.NewV4())

	ext := Extension{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
		Name:       "Test Extension",
		Detail:     "Test extension description",
		EndpointID: "endpoint_123",
		AORID:      "aor_123",
		AuthID:     "auth_123",
		Extension:  "1001",
		DomainName: "ext.example.com",
		Realm:      "example.com",
		Username:   "ext_user",
		Password:   "secret123",
		TMCreate:   func() *time.Time { t := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC); return &t }(),
		TMUpdate:   func() *time.Time { t := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC); return &t }(),
		TMDelete:   nil,
	}

	if ext.ID != id {
		t.Errorf("Extension.ID = %v, expected %v", ext.ID, id)
	}
	if ext.CustomerID != customerID {
		t.Errorf("Extension.CustomerID = %v, expected %v", ext.CustomerID, customerID)
	}
	if ext.Name != "Test Extension" {
		t.Errorf("Extension.Name = %v, expected %v", ext.Name, "Test Extension")
	}
	if ext.Detail != "Test extension description" {
		t.Errorf("Extension.Detail = %v, expected %v", ext.Detail, "Test extension description")
	}
	if ext.EndpointID != "endpoint_123" {
		t.Errorf("Extension.EndpointID = %v, expected %v", ext.EndpointID, "endpoint_123")
	}
	if ext.AORID != "aor_123" {
		t.Errorf("Extension.AORID = %v, expected %v", ext.AORID, "aor_123")
	}
	if ext.AuthID != "auth_123" {
		t.Errorf("Extension.AuthID = %v, expected %v", ext.AuthID, "auth_123")
	}
	if ext.Extension != "1001" {
		t.Errorf("Extension.Extension = %v, expected %v", ext.Extension, "1001")
	}
	if ext.DomainName != "ext.example.com" {
		t.Errorf("Extension.DomainName = %v, expected %v", ext.DomainName, "ext.example.com")
	}
	if ext.Realm != "example.com" {
		t.Errorf("Extension.Realm = %v, expected %v", ext.Realm, "example.com")
	}
	if ext.Username != "ext_user" {
		t.Errorf("Extension.Username = %v, expected %v", ext.Username, "ext_user")
	}
	if ext.Password != "secret123" {
		t.Errorf("Extension.Password = %v, expected %v", ext.Password, "secret123")
	}
}

func TestExtension_GenerateSIPAuth(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	customerID := uuid.Must(uuid.NewV4())

	ext := Extension{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
		Realm:    "test.realm.com",
		Username: "testuser",
		Password: "testpass",
	}

	result := ext.GenerateSIPAuth()

	if result.ID != id {
		t.Errorf("GenerateSIPAuth().ID = %v, expected %v", result.ID, id)
	}
	if result.ReferenceType != sipauth.ReferenceTypeExtension {
		t.Errorf("GenerateSIPAuth().ReferenceType = %v, expected %v", result.ReferenceType, sipauth.ReferenceTypeExtension)
	}
	if len(result.AuthTypes) != 1 {
		t.Errorf("GenerateSIPAuth().AuthTypes length = %v, expected %v", len(result.AuthTypes), 1)
	}
	if result.AuthTypes[0] != sipauth.AuthTypeBasic {
		t.Errorf("GenerateSIPAuth().AuthTypes[0] = %v, expected %v", result.AuthTypes[0], sipauth.AuthTypeBasic)
	}
	if result.Realm != "test.realm.com" {
		t.Errorf("GenerateSIPAuth().Realm = %v, expected %v", result.Realm, "test.realm.com")
	}
	if result.Username != "testuser" {
		t.Errorf("GenerateSIPAuth().Username = %v, expected %v", result.Username, "testuser")
	}
	if result.Password != "testpass" {
		t.Errorf("GenerateSIPAuth().Password = %v, expected %v", result.Password, "testpass")
	}
	if len(result.AllowedIPs) != 0 {
		t.Errorf("GenerateSIPAuth().AllowedIPs length = %v, expected %v", len(result.AllowedIPs), 0)
	}
}

func Test_Extension_WithoutPassword(t *testing.T) {
	source := &Extension{Name: "test name", Username: "test username", Password: "dummy-password"}

	res := source.WithoutPassword()

	expect := *source
	expect.Password = ""
	if !reflect.DeepEqual(res, &expect) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", &expect, res)
	}
	if source.Password != "dummy-password" {
		t.Errorf("Wrong match. the receiver must keep its password, got: %q", source.Password)
	}
}
