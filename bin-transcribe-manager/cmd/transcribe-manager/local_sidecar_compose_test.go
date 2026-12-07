package main

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"monorepo/bin-transcribe-manager/internal/configkeys"
)

// Local STT sidecar stack (VOIP-1762): the limits that the measurement of the design is based on, a
// version tag that matches the VERSION file (not the commit sha placeholder), and no replicas
// (one process serves both Go replicas).
func Test_localSidecarStack(t *testing.T) {
	raw, err := os.ReadFile("../../komodo/localstt/docker-compose.yml")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	var doc struct {
		Services map[string]struct {
			Image       string   `yaml:"image"`
			CPUs        float64  `yaml:"cpus"`
			MemLimit    string   `yaml:"mem_limit"`
			Environment []string `yaml:"environment"`
			CapDrop     []string `yaml:"cap_drop"`
			SecurityOpt []string `yaml:"security_opt"`
			Healthcheck *struct {
				Test []string `yaml:"test"`
			} `yaml:"healthcheck"`
			Deploy *struct {
				Replicas int `yaml:"replicas"`
			} `yaml:"deploy"`
		} `yaml:"services"`
	}
	if errParse := yaml.Unmarshal(raw, &doc); errParse != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errParse)
	}
	if len(doc.Services) != 1 {
		t.Fatalf("Wrong match. expect: one service, got: %d", len(doc.Services))
	}
	svc, ok := doc.Services["localstt"]
	if !ok {
		t.Fatalf("Wrong match. expect: the service localstt")
	}

	version, err := os.ReadFile("../../scripts/localstt/VERSION")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if want := "voipbin/bin-transcribe-localstt:" + strings.TrimSpace(string(version)); svc.Image != want {
		t.Errorf("Wrong match. image expect: %s, got: %s", want, svc.Image)
	}
	if strings.Contains(svc.Image, "__IMAGE_TAG__") {
		t.Errorf("Wrong match. the sidecar stack has a version tag, not the commit tag placeholder")
	}
	if svc.CPUs != 2 || svc.MemLimit != "1536m" {
		t.Errorf("Wrong match. expect: cpus 2, mem_limit 1536m, got: %v %q", svc.CPUs, svc.MemLimit)
	}
	if len(svc.CapDrop) != 1 || svc.CapDrop[0] != "ALL" || len(svc.SecurityOpt) != 1 || svc.SecurityOpt[0] != "no-new-privileges:true" {
		t.Errorf("Wrong match. expect: cap_drop ALL and no-new-privileges, got: %v %v", svc.CapDrop, svc.SecurityOpt)
	}
	if svc.Healthcheck == nil || len(svc.Healthcheck.Test) == 0 {
		t.Errorf("Wrong match. expect: a healthcheck")
	}
	if svc.Deploy != nil && svc.Deploy.Replicas > 1 {
		t.Errorf("Wrong match. expect: no replicas")
	}

	env := map[string]string{}
	for _, item := range svc.Environment {
		name, value, _ := strings.Cut(item, "=")
		env[name] = value
	}
	for name, want := range map[string]string{"LOCAL_STT_LANGUAGES": "en,es", "LOCAL_STT_MAX_STREAMS": "4", "MOONSHINE_ORT_SINGLE_THREAD": "1"} {
		if env[name] != want {
			t.Errorf("Wrong match. %s expect: %q, got: %q", name, want, env[name])
		}
	}
}

// The Go stack has the endpoint variable with an empty value (no local provider until the sidecar
// stack runs and the value is set), and the sidecar stacks are not auto-deployed.
func Test_localEndpointIsEmptyByDefault(t *testing.T) {
	env := composeEnvironment(t)

	value, ok := env[configkeys.EnvLocalSTTEndpoint]
	if !ok || value != "" {
		t.Errorf("Wrong match. %s expect: set and empty, got: %q %v", configkeys.EnvLocalSTTEndpoint, value, ok)
	}

	list, err := os.ReadFile("../../../.circleci/auto-deploy-services.txt")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, line := range strings.Split(string(list), "\n") {
		if strings.Contains(line, "transcribe-localstt") {
			t.Errorf("Wrong match. the sidecar must not be in the auto-deploy list: %s", line)
		}
	}
}
