package email

import (
	"encoding/json"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/eventtopic"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Email publishes events on the global topic exchange `bin-manager.event` and must therefore
// carry an explicit subscription address (VOIP-1419). The assertion pins the POINTER type: the
// event data reaches notifyhandler as a pointer. PublishEvent and PublishWebhookEvent require
// eventtopic.SubscriptionIdentifier, so a VALUE of this pointer-receiver type does not compile at
// the publish site.
var _ eventtopic.SubscriptionIdentifier = (*Email)(nil)

// TestEmailEventSubscriptionID asserts the subscription address is the email's OWN id --
// mutation-checked against the plausible wrong answers (CustomerID, ActiveflowID), which carry
// distinct UUIDs so returning any of them fails the test.
func TestEmailEventSubscriptionID(t *testing.T) {
	emailID := uuid.Must(uuid.NewV4())
	customerID := uuid.Must(uuid.NewV4())
	activeflowID := uuid.Must(uuid.NewV4())

	e := &Email{
		Identity: commonidentity.Identity{
			ID:         emailID,
			CustomerID: customerID,
		},
		ActiveflowID: activeflowID,
	}

	res := e.EventSubscriptionID()
	if res != emailID.String() {
		t.Errorf("Wrong match. expect: %s, got: %s", emailID.String(), res)
	}
	if res == customerID.String() {
		t.Errorf("Email must not be addressed by its customer id. got: %s", res)
	}
	if res == activeflowID.String() {
		t.Errorf("Email must not be addressed by its activeflow id. got: %s", res)
	}

	// zero value: the address degrades to uuid.Nil, never panics.
	if res := (&Email{}).EventSubscriptionID(); res != uuid.Nil.String() {
		t.Errorf("Wrong match. expect: %s, got: %s", uuid.Nil.String(), res)
	}
}

func TestEmail(t *testing.T) {
	tests := []struct {
		name string

		activeflowID        uuid.UUID
		providerType        ProviderType
		providerReferenceID string
		status              Status
		subject             string
		content             string
	}{
		{
			name: "creates_email_with_all_fields",

			activeflowID:        uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440001"),
			providerType:        ProviderTypeSendgrid,
			providerReferenceID: "sendgrid-ref-123",
			status:              StatusDelivered,
			subject:             "Test Subject",
			content:             "Test email content",
		},
		{
			name: "creates_email_with_empty_fields",

			activeflowID:        uuid.Nil,
			providerType:        "",
			providerReferenceID: "",
			status:              StatusNone,
			subject:             "",
			content:             "",
		},
		{
			name: "creates_email_with_initiated_status",

			activeflowID:        uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440002"),
			providerType:        ProviderTypeSendgrid,
			providerReferenceID: "sendgrid-ref-456",
			status:              StatusInitiated,
			subject:             "Welcome",
			content:             "Welcome to our service!",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := &Email{
				ActiveflowID:        tt.activeflowID,
				ProviderType:        tt.providerType,
				ProviderReferenceID: tt.providerReferenceID,
				Status:              tt.status,
				Subject:             tt.subject,
				Content:             tt.content,
			}

			if e.ActiveflowID != tt.activeflowID {
				t.Errorf("Wrong ActiveflowID. expect: %s, got: %s", tt.activeflowID, e.ActiveflowID)
			}
			if e.ProviderType != tt.providerType {
				t.Errorf("Wrong ProviderType. expect: %s, got: %s", tt.providerType, e.ProviderType)
			}
			if e.ProviderReferenceID != tt.providerReferenceID {
				t.Errorf("Wrong ProviderReferenceID. expect: %s, got: %s", tt.providerReferenceID, e.ProviderReferenceID)
			}
			if e.Status != tt.status {
				t.Errorf("Wrong Status. expect: %s, got: %s", tt.status, e.Status)
			}
			if e.Subject != tt.subject {
				t.Errorf("Wrong Subject. expect: %s, got: %s", tt.subject, e.Subject)
			}
			if e.Content != tt.content {
				t.Errorf("Wrong Content. expect: %s, got: %s", tt.content, e.Content)
			}
		})
	}
}

func TestProviderTypeConstants(t *testing.T) {
	tests := []struct {
		name     string
		constant ProviderType
		expected string
	}{
		{
			name:     "provider_type_sendgrid",
			constant: ProviderTypeSendgrid,
			expected: "sendgrid",
		},
		{
			name:     "provider_type_mailgun",
			constant: ProviderTypeMailgun,
			expected: "mailgun",
		},
		{
			name:     "provider_type_none",
			constant: ProviderTypeNone,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if string(tt.constant) != tt.expected {
				t.Errorf("Wrong constant value. expect: %s, got: %s", tt.expected, tt.constant)
			}
		})
	}
}

func TestAttachment(t *testing.T) {
	tests := []struct {
		name string

		referenceType AttachmentReferenceType
		referenceID   uuid.UUID
	}{
		{
			name: "creates_attachment_with_recording",

			referenceType: AttachmentReferenceTypeRecording,
			referenceID:   uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440001"),
		},
		{
			name: "creates_attachment_with_none_type",

			referenceType: AttachmentReferenceTypeNone,
			referenceID:   uuid.Nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &Attachment{
				ReferenceType: tt.referenceType,
				ReferenceID:   tt.referenceID,
			}

			if a.ReferenceType != tt.referenceType {
				t.Errorf("Wrong ReferenceType. expect: %s, got: %s", tt.referenceType, a.ReferenceType)
			}
			if a.ReferenceID != tt.referenceID {
				t.Errorf("Wrong ReferenceID. expect: %s, got: %s", tt.referenceID, a.ReferenceID)
			}
		})
	}
}

func TestStatusConstants(t *testing.T) {
	tests := []struct {
		name     string
		constant Status
		expected string
	}{
		{
			name:     "status_none",
			constant: StatusNone,
			expected: "",
		},
		{
			name:     "status_initiated",
			constant: StatusInitiated,
			expected: "initiated",
		},
		{
			name:     "status_processed",
			constant: StatusProcessed,
			expected: "processed",
		},
		{
			name:     "status_delivered",
			constant: StatusDelivered,
			expected: "delivered",
		},
		{
			name:     "status_open",
			constant: StatusOpen,
			expected: "open",
		},
		{
			name:     "status_click",
			constant: StatusClick,
			expected: "click",
		},
		{
			name:     "status_bounce",
			constant: StatusBounce,
			expected: "bounce",
		},
		{
			name:     "status_dropped",
			constant: StatusDropped,
			expected: "dropped",
		},
		{
			name:     "status_deferred",
			constant: StatusDeffered,
			expected: "deferred",
		},
		{
			name:     "status_unsubscribe",
			constant: StatusUnsubscribe,
			expected: "unsubscribe",
		},
		{
			name:     "status_spamreport",
			constant: StatusSpamreport,
			expected: "spamreport",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if string(tt.constant) != tt.expected {
				t.Errorf("Wrong constant value. expect: %s, got: %s", tt.expected, tt.constant)
			}
		})
	}
}

func TestAttachmentReferenceTypeConstants(t *testing.T) {
	tests := []struct {
		name     string
		constant AttachmentReferenceType
		expected string
	}{
		{
			name:     "attachment_reference_type_none",
			constant: AttachmentReferenceTypeNone,
			expected: "",
		},
		{
			name:     "attachment_reference_type_recording",
			constant: AttachmentReferenceTypeRecording,
			expected: "recording",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if string(tt.constant) != tt.expected {
				t.Errorf("Wrong constant value. expect: %s, got: %s", tt.expected, tt.constant)
			}
		})
	}
}

func TestConvertWebhookMessage(t *testing.T) {
	tests := []struct {
		name  string
		email *Email
	}{
		{
			name: "converts_email_to_webhook_message",
			email: &Email{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440001"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440002"),
				},
				Source: &commonaddress.Address{
					Type:   commonaddress.TypeEmail,
					Target: "test@voipbin.net",
				},
				Destinations: []commonaddress.Address{
					{
						Type:   commonaddress.TypeEmail,
						Target: "dest@voipbin.net",
					},
				},
				Status:  StatusDelivered,
				Subject: "Test Subject",
				Content: "Test Content",
				Attachments: []Attachment{
					{
						ReferenceType: AttachmentReferenceTypeRecording,
						ReferenceID:   uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440003"),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.email.ConvertWebhookMessage()

			if result == nil {
				t.Fatal("Expected non-nil webhook message")
			}

			if result.ID != tt.email.ID {
				t.Errorf("Wrong ID. expect: %s, got: %s", tt.email.ID, result.ID)
			}
			if result.CustomerID != tt.email.CustomerID {
				t.Errorf("Wrong CustomerID. expect: %s, got: %s", tt.email.CustomerID, result.CustomerID)
			}
			if result.Status != tt.email.Status {
				t.Errorf("Wrong Status. expect: %s, got: %s", tt.email.Status, result.Status)
			}
			if result.Subject != tt.email.Subject {
				t.Errorf("Wrong Subject. expect: %s, got: %s", tt.email.Subject, result.Subject)
			}
			if result.Content != tt.email.Content {
				t.Errorf("Wrong Content. expect: %s, got: %s", tt.email.Content, result.Content)
			}
			if len(result.Attachments) != len(tt.email.Attachments) {
				t.Errorf("Wrong Attachments length. expect: %d, got: %d", len(tt.email.Attachments), len(result.Attachments))
			}
		})
	}
}

func TestCreateWebhookEvent(t *testing.T) {
	tests := []struct {
		name  string
		email *Email
	}{
		{
			name: "creates_webhook_event_json",
			email: &Email{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440001"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440002"),
				},
				Source: &commonaddress.Address{
					Type:   commonaddress.TypeEmail,
					Target: "test@voipbin.net",
				},
				Destinations: []commonaddress.Address{
					{
						Type:   commonaddress.TypeEmail,
						Target: "dest@voipbin.net",
					},
				},
				Status:  StatusDelivered,
				Subject: "Test Subject",
				Content: "Test Content",
				Attachments: []Attachment{
					{
						ReferenceType: AttachmentReferenceTypeRecording,
						ReferenceID:   uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440003"),
					},
				},
			},
		},
		{
			name: "creates_webhook_event_with_empty_email",
			email: &Email{
				Identity: commonidentity.Identity{
					ID:         uuid.Nil,
					CustomerID: uuid.Nil,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := tt.email.CreateWebhookEvent()

			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			if result == nil {
				t.Fatal("Expected non-nil webhook event")
			}

			if len(result) == 0 {
				t.Fatal("Expected non-empty webhook event")
			}

			// Verify it's valid JSON
			var parsed map[string]interface{}
			if err := json.Unmarshal(result, &parsed); err != nil {
				t.Errorf("Result is not valid JSON: %v", err)
			}
		})
	}
}
