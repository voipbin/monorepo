package listenhandler

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/models/sock"
)

// The body of a request can hold the text of a visitor or an address: it is in no log of processRequest.
func Test_processRequest_bodyIsNotLogged(t *testing.T) {
	const address = "visitor@example.com"

	for _, uri := range []string{"/v1/unknown", "/v1/activeflows"} {
		logs := &bytes.Buffer{}
		logrus.SetOutput(logs)
		logrus.SetLevel(logrus.DebugLevel)
		t.Cleanup(func() {
			logrus.SetOutput(os.Stderr)
			logrus.SetLevel(logrus.InfoLevel)
		})

		h := &listenHandler{}
		_, _ = h.processRequest(&sock.Request{URI: uri, Method: sock.RequestMethodPost, DataType: "application/json", Data: []byte(`{"text":"` + address + `"`)})
		checked := 0
		for _, line := range strings.Split(logs.String(), "\n") {
			if !strings.Contains(line, "func=processRequest") {
				continue
			}
			checked++
			if strings.Contains(line, address) {
				t.Errorf("Wrong match. uri: %s, got: %s", uri, line)
			}
		}
		if checked == 0 {
			t.Errorf("Wrong match. uri: %s, no log of processRequest: %s", uri, logs.String())
		}
	}
}
