package controlcli

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func Test_ResolveUUID(t *testing.T) {
	tests := []struct {
		name string

		value string

		expectErr string
		expectRes string
	}{
		{
			name:      "empty value is required",
			value:     "",
			expectErr: "Agent ID is required",
		},
		{
			name:      "not a uuid",
			value:     "not-a-uuid",
			expectErr: "invalid format for Agent ID: 'not-a-uuid' is not a valid UUID",
		},
		{
			name:      "the nil uuid is not accepted",
			value:     "00000000-0000-0000-0000-000000000000",
			expectErr: "invalid format for Agent ID: '00000000-0000-0000-0000-000000000000' is not a valid UUID",
		},
		{
			name:      "valid uuid",
			value:     "464a277e-2d8d-11ef-8bc6-d7b95604d6f6",
			expectRes: "464a277e-2d8d-11ef-8bc6-d7b95604d6f6",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ResolveUUID(tt.value, "Agent ID")
			if tt.expectErr != "" {
				if err == nil || err.Error() != tt.expectErr {
					t.Errorf("Wrong match. expect error: %q, got: %v", tt.expectErr, err)
				}
				if res.String() != "00000000-0000-0000-0000-000000000000" {
					t.Errorf("Wrong match. expect the nil uuid on error, got: %s", res)
				}
				return
			}

			if err != nil {
				t.Fatalf("Wrong match. expect ok, got: %v", err)
			}
			if res.String() != tt.expectRes {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectRes, res)
			}
		})
	}
}

func Test_ResolveString(t *testing.T) {
	tests := []struct {
		name string

		value string

		expectErr string
		expectRes string
	}{
		{
			name:      "empty value is required",
			value:     "",
			expectErr: "Username is required",
		},
		{
			name:      "a value is returned as it is",
			value:     " spaced value ",
			expectRes: " spaced value ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ResolveString(tt.value, "Username")
			if tt.expectErr != "" {
				if err == nil || err.Error() != tt.expectErr {
					t.Errorf("Wrong match. expect error: %q, got: %v", tt.expectErr, err)
				}
				if res != "" {
					t.Errorf("Wrong match. expect an empty string on error, got: %q", res)
				}
				return
			}

			if err != nil {
				t.Fatalf("Wrong match. expect ok, got: %v", err)
			}
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectRes, res)
			}
		})
	}
}

// captureStdout runs f with the standard output replaced by a pipe and returns what f wrote. It is
// not used from parallel tests, as the standard output is a process wide value.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("Could not create the pipe. err: %v", err)
	}
	os.Stdout = w

	done := make(chan string)
	go func() {
		out, _ := io.ReadAll(r)
		done <- string(out)
	}()

	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		os.Stdout = orig
		_ = w.Close()
	}
	t.Cleanup(restore)

	f()
	restore()

	out := <-done
	_ = r.Close()
	return out
}

func Test_PrintJSON(t *testing.T) {
	t.Run("indents the value with two spaces and ends with a newline", func(t *testing.T) {
		var err error
		out := captureStdout(t, func() {
			err = PrintJSON(map[string]any{"id": "a", "n": 1})
		})
		if err != nil {
			t.Fatalf("Wrong match. expect ok, got: %v", err)
		}

		expect := "{\n  \"id\": \"a\",\n  \"n\": 1\n}\n"
		if out != expect {
			t.Errorf("Wrong match.\nexpect: %q\ngot: %q", expect, out)
		}
	})

	t.Run("html characters are escaped as the json package does", func(t *testing.T) {
		out := captureStdout(t, func() {
			_ = PrintJSON(map[string]any{"v": "<a&b>"})
		})

		expect := "{\n  \"v\": \"\\u003ca\\u0026b\\u003e\"\n}\n"
		if out != expect {
			t.Errorf("Wrong match.\nexpect: %q\ngot: %q", expect, out)
		}
	})

	t.Run("a list is indented per element", func(t *testing.T) {
		out := captureStdout(t, func() {
			_ = PrintJSON([]int{1, 2})
		})

		expect := "[\n  1,\n  2\n]\n"
		if out != expect {
			t.Errorf("Wrong match.\nexpect: %q\ngot: %q", expect, out)
		}
	})

	t.Run("unserializable value returns an error and prints nothing", func(t *testing.T) {
		var err error
		out := captureStdout(t, func() {
			err = PrintJSON(make(chan int))
		})
		if err == nil || !strings.HasPrefix(err.Error(), "failed to marshal JSON: ") {
			t.Errorf("Wrong match. expect a marshal error, got: %v", err)
		}
		if out != "" {
			t.Errorf("Wrong match. expect no output, got: %q", out)
		}
	})
}

func Test_PrintJSONTo(t *testing.T) {
	t.Run("writes to the writer and not to the standard output", func(t *testing.T) {
		var buf bytes.Buffer
		var err error
		out := captureStdout(t, func() {
			err = PrintJSONTo(&buf, map[string]any{"id": "a"})
		})
		if err != nil {
			t.Fatalf("Wrong match. expect ok, got: %v", err)
		}

		expect := "{\n  \"id\": \"a\"\n}\n"
		if buf.String() != expect {
			t.Errorf("Wrong match.\nexpect: %q\ngot: %q", expect, buf.String())
		}
		if out != "" {
			t.Errorf("Wrong match. expect nothing on the standard output, got: %q", out)
		}
	})

	t.Run("unserializable value returns an error and writes nothing", func(t *testing.T) {
		var buf bytes.Buffer
		err := PrintJSONTo(&buf, make(chan int))
		if err == nil || !strings.HasPrefix(err.Error(), "failed to marshal JSON: ") {
			t.Errorf("Wrong match. expect a marshal error, got: %v", err)
		}
		if buf.Len() != 0 {
			t.Errorf("Wrong match. expect no output, got: %q", buf.String())
		}
	})
}
