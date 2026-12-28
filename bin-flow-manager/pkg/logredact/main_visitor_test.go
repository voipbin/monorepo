package logredact

import (
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

// the option of visitor_verification is masked like the one of the other verification actions.
func Test_Fire_visitorVerification(t *testing.T) {
	const address = "visitor.name@example.com"

	for _, key := range []string{"message", "subject", "email"} {
		t.Run(key, func(t *testing.T) {
			Reset()
			t.Cleanup(Reset)

			log, buf := testLogger(t)
			log.WithFields(logrus.Fields{"action": map[string]any{"type": "visitor_verification", "option": map[string]any{key: "text " + address}}}).Debug("x")
			if strings.Contains(buf.String(), address) {
				t.Errorf("Wrong match. got: %s", buf.String())
			}
		})
	}
}
