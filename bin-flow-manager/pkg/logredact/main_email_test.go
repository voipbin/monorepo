package logredact

import (
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func Test_Fire_email(t *testing.T) {
	Reset()
	t.Cleanup(Reset)

	const address = "visitor.name@example.com"
	long := strings.Repeat("a", 60) + "@" + strings.Repeat("b", 100) + ".example.com"

	tests := []struct {
		name   string
		fields logrus.Fields
		secret string
	}{
		{"verified address", logrus.Fields{"variable": map[string]string{"verify.email": address}}, address},
		{"collected address", logrus.Fields{"variable": map[string]string{"voipbin.collect.email": address}}, address},
		{"address inside the visitor text", logrus.Fields{"variable": map[string]string{"voipbin.conversation_message.text": "I am Name <" + address + ">"}}, address},
		{"text with a variable reference", logrus.Fields{"variable": map[string]string{"voipbin.conversation_message.text": "${x} " + address}}, address},
		{"action option", logrus.Fields{"action": map[string]any{"type": "email_verification", "option": map[string]any{"email": address}}}, address},
		{"subject of the action", logrus.Fields{"action": map[string]any{"type": "email_verification", "option": map[string]any{"subject": "subject for " + address}}}, address},
		{"message of the action", logrus.Fields{"action": map[string]any{"type": "email_verification", "option": map[string]any{"message": "message for " + address}}}, address},
		{"long address", logrus.Fields{"variable": map[string]string{"verify.email": long}}, long},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Reset()
			log, buf := testLogger(t)
			log.WithFields(tt.fields).Debug("x")
			if strings.Contains(buf.String(), tt.secret) {
				t.Errorf("Wrong match. got: %s", buf.String())
			}
		})
	}
}

func Test_RegisterEmail(t *testing.T) {
	const address = "visitor.name@example.com"
	long := strings.Repeat("a", 60) + "@" + strings.Repeat("b", 100) + ".example.com"
	log, buf := testLogger(t)
	RegisterEmail("hello there")
	RegisterEmail(address, long)
	RegisterSensitive("verify.email", "other.person@example.com")

	log.WithField("custom", address).Infof("sent to %s and %s, said hello there, to other.person@example.com", long, address)
	for _, secret := range []string{address, long, "other.person@example.com"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("Wrong match. got: %s", buf.String())
		}
	}
	if !strings.Contains(buf.String(), "hello there") {
		t.Errorf("Wrong match. a text without an address is not registered. got: %s", buf.String())
	}
}
