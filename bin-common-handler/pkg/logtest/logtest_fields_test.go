package logtest

import (
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func Test_Dump_fieldsNotMarshalable(t *testing.T) {
	c := New(t)

	// a channel can not be encoded as json, so the dump names that instead of dropping the entry
	logrus.WithField("a", make(chan int)).Info("entry with a channel field")

	dump := c.Dump()
	if !strings.Contains(dump, "entry with a channel field") {
		t.Errorf("Wrong dump. expect: the message, got: %q", dump)
	}
	if !strings.Contains(dump, "(fields not marshalable)") {
		t.Errorf("Wrong dump. expect: the marker of the fields, got: %q", dump)
	}
}

func Test_Entries_HasLevel_Count(t *testing.T) {
	c := New(t)

	logrus.Info("one")
	logrus.Info("two")
	logrus.Warn("three")

	if len(c.Entries()) != 3 {
		t.Errorf("Wrong entries. expect: 3, got: %d", len(c.Entries()))
	}
	if !c.HasLevel(logrus.WarnLevel) {
		t.Errorf("Wrong match. expect the warn level to be found")
	}
	if c.HasLevel(logrus.ErrorLevel) {
		t.Errorf("Wrong match. expect the error level to be absent")
	}
	if c.Count(logrus.InfoLevel) != 2 || c.Count(logrus.WarnLevel) != 1 || c.Count(logrus.ErrorLevel) != 0 {
		t.Errorf("Wrong count. info: %d, warn: %d, error: %d", c.Count(logrus.InfoLevel), c.Count(logrus.WarnLevel), c.Count(logrus.ErrorLevel))
	}
}

func Test_HasLevel_otherLevels(t *testing.T) {
	c := New(t)

	logrus.Warn("only a warning")

	if c.HasLevel(logrus.InfoLevel) || c.HasLevel(logrus.DebugLevel) || c.HasLevel(logrus.ErrorLevel) {
		t.Errorf("Wrong match. expect only the warn level to be found")
	}
	if !c.HasLevel(logrus.WarnLevel) {
		t.Errorf("Wrong match. expect the warn level to be found")
	}
}

func Test_AssertAbsent_everyText(t *testing.T) {
	c := New(t)
	logrus.WithField("a", "contains-second-text").Info("x")

	if !failed(func(rec *testing.T) { c.AssertAbsent(rec, "not-present", "second-text") }) {
		t.Errorf("a later text of the list must be checked too")
	}
	if failed(func(rec *testing.T) { c.AssertAbsent(rec, "not-present", "another-absent") }) {
		t.Errorf("a list of absent texts must pass")
	}
}

// the base64 form of "??>" is "Pz8+", which the url encoding and the raw encoding spell differently
func Test_AssertAbsent_base64WithPlus(t *testing.T) {
	c := New(t)
	logrus.WithField("a", map[string][]byte{"k": []byte("??>")}).Info("x")

	if !failed(func(rec *testing.T) { c.AssertAbsent(rec, "??>") }) {
		t.Errorf("the standard base64 form of a nested value must be detected")
	}
}

func Test_New_collectsDebug(t *testing.T) {
	c := New(t)

	logrus.Debug("a debug line")

	if c.Len() != 1 || !c.HasLevel(logrus.DebugLevel) {
		t.Errorf("Wrong match. expect the debug line to be captured, got: %d entries", c.Len())
	}
}

type fieldWithForms struct{}

func (fieldWithForms) MarshalJSON() ([]byte, error) { return []byte(`"json-form"`), nil }
func (fieldWithForms) String() string               { return "printed-form" }

func Test_Dump_forms(t *testing.T) {
	c := New(t)

	logrus.WithField("a", fieldWithForms{}).Info("message-form")

	dump := c.Dump()
	for _, want := range []string{"message-form", "json-form", "printed-form"} {
		if !strings.Contains(dump, want) {
			t.Errorf("Wrong dump. expect %q, got: %q", want, dump)
		}
	}
}

func Test_Dump_bytesFieldIsText(t *testing.T) {
	c := New(t)

	logrus.WithField("a", []byte("plain-bytes")).Info("x")

	if !strings.Contains(c.Dump(), "plain-bytes") {
		t.Errorf("Wrong dump. expect the bytes of a field to be shown as text, got: %q", c.Dump())
	}
}

func Test_New_restoresLoggerOnCleanup(t *testing.T) {
	prev := logrus.GetLevel()
	logrus.SetLevel(logrus.WarnLevel)
	defer logrus.SetLevel(prev)

	var inner *Capture
	t.Run("inner", func(t *testing.T) {
		inner = New(t)
		if logrus.GetLevel() != logrus.DebugLevel {
			t.Errorf("Wrong level. expect: debug, got: %s", logrus.GetLevel())
		}
	})

	if logrus.GetLevel() != logrus.WarnLevel {
		t.Errorf("Wrong level. expect the level before New to be restored, got: %s", logrus.GetLevel())
	}

	logrus.Warn("after the cleanup")
	if inner.Len() != 0 {
		t.Errorf("Wrong match. expect the hook to be removed, got %d entries", inner.Len())
	}
}
