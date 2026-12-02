package request

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// Test_V1DataProvidersIDPut_allowedFields pins the fields the update API accepts: the health fields
// (health_status, health_checked_at, result_code) are written only by the health check.
func Test_V1DataProvidersIDPut_allowedFields(t *testing.T) {
	typ := reflect.TypeOf(V1DataProvidersIDPut{})

	got := []string{}
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		got = append(got, name)
	}
	sort.Strings(got)

	expect := []string{"codecs", "detail", "hostname", "name", "tech_headers", "tech_postfix", "tech_prefix", "type"}
	if !reflect.DeepEqual(got, expect) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, got)
	}

	// a body that carries the health fields leaves them unread
	var req V1DataProvidersIDPut
	if err := json.Unmarshal([]byte(`{"health_status":"healthy","result_code":"200","name":"x"}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Name == nil || *req.Name != "x" {
		t.Errorf("name must be read")
	}
}
