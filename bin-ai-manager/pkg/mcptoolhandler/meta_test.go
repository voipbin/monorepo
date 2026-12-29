package mcptoolhandler

import (
	"encoding/json"
	"testing"
)

func Test_toolsCallParams_meta(t *testing.T) {
	without, err := json.Marshal(toolsCallParams{Name: "a", Arguments: map[string]any{}})
	if err != nil || string(without) != `{"name":"a","arguments":{}}` {
		t.Errorf("without meta: %s, %v", without, err)
	}

	// an argument of the same name does not change the identity.
	with, err := json.Marshal(toolsCallParams{
		Name:      "a",
		Arguments: map[string]any{"_meta": map[string]any{"voipbin.net/verified_visitor": map[string]any{"phone_number": "+10000000000"}}},
		Meta:      map[string]any{"voipbin.net/verified_visitor": map[string]string{"phone_number": "+821012345678"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	res := struct {
		Meta map[string]map[string]string `json:"_meta"`
	}{}
	if err := json.Unmarshal(with, &res); err != nil {
		t.Fatal(err)
	}
	if got := res.Meta["voipbin.net/verified_visitor"]["phone_number"]; got != "+821012345678" {
		t.Errorf("identity: %s", got)
	}
}
