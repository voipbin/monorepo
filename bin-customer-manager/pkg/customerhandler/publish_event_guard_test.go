package customerhandler

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-customer-manager/models/customer"

	gomock "go.uber.org/mock/gomock"
)

const publishEventFile = "publish_event.go"

// forbiddenPublish returns the positions of the selectors named Publish* in a source file.
// Every selector is checked, not only the calls, so a method value that is assigned to a
// variable and called later is found too.
func forbiddenPublish(fset *token.FileSet, f *ast.File) []token.Position {
	var found []token.Position

	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if ok && strings.HasPrefix(sel.Sel.Name, "Publish") {
			found = append(found, fset.Position(sel.Pos()))
		}
		return true
	})

	return found
}

// helperCalls counts the calls of the two publish helpers in a source file.
func helperCalls(f *ast.File) map[string]int {
	counts := map[string]int{}

	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && (sel.Sel.Name == "publishCustomerEvent" || sel.Sel.Name == "publishCustomerCreatedEvent") {
			counts[sel.Sel.Name]++
		}
		return true
	})

	return counts
}

func parseSource(t *testing.T, name, src string) (*token.FileSet, *ast.File) {
	t.Helper()

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		t.Fatalf("Could not parse the source. err: %v", err)
	}

	return fset, f
}

func Test_forbiddenPublish(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		expect int
	}{
		{
			name:   "direct call",
			src:    "package p\nfunc f(h *H) { h.notifyHandler.PublishEvent(ctx, t, c) }",
			expect: 1,
		},
		{
			name:   "method value assigned to a variable",
			src:    "package p\nfunc f(h *H) { g := h.notifyHandler.PublishEvent; g(ctx, t, c) }",
			expect: 1,
		},
		{
			name:   "other publish method",
			src:    "package p\nfunc f(h *H) { h.notifyHandler.PublishEventRaw(ctx, t, c) }",
			expect: 1,
		},
		{
			name:   "helper call only",
			src:    "package p\nfunc f(h *H) { h.publishCustomerEvent(ctx, t, c) }",
			expect: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fset, f := parseSource(t, "x.go", tt.src)

			if got := len(forbiddenPublish(fset, f)); got != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, got)
			}
		})
	}
}

// Test_noRawPublish fails when a source file of this package publishes a customer event without
// the helpers, because the event would carry the webhook secret.
//
// It checks the selectors named Publish* of this package only: a wrapper with another name, or a
// publish from another package, is out of its reach.
//
// The number of helper calls is pinned on purpose: a new publish site is expected to use a helper,
// and adding one means updating the numbers here.
func Test_noRawPublish(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("Could not list the files. err: %v", err)
	}
	sort.Strings(files)

	helperFileSelectors := 0
	counts := map[string]int{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "mock_") {
			continue
		}

		src, errRead := os.ReadFile(name)
		if errRead != nil {
			t.Fatalf("Could not read the file. err: %v", errRead)
		}
		fset, f := parseSource(t, name, string(src))

		found := forbiddenPublish(fset, f)
		if name == publishEventFile {
			helperFileSelectors = len(found)
		} else {
			for _, pos := range found {
				t.Errorf("Publish without the helpers: %s", pos)
			}
		}

		for k, v := range helperCalls(f) {
			if name != publishEventFile {
				counts[k] += v
			}
		}
	}

	if helperFileSelectors < 2 {
		t.Errorf("The helper file has %d publish selectors, expected at least 2.", helperFileSelectors)
	}
	if counts["publishCustomerEvent"] != 10 {
		t.Errorf("Wrong number of publishCustomerEvent calls. expect: 10, got: %d", counts["publishCustomerEvent"])
	}
	if counts["publishCustomerCreatedEvent"] != 2 {
		t.Errorf("Wrong number of publishCustomerCreatedEvent calls. expect: 2, got: %d", counts["publishCustomerCreatedEvent"])
	}
}

func Test_publishCustomerEvent_nil(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no PublishEvent expectation: a call fails the test
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	h := &customerHandler{notifyHandler: mockNotify}

	h.publishCustomerEvent(context.Background(), customer.EventTypeCustomerUpdated, nil)
	h.publishCustomerCreatedEvent(context.Background(), nil, false)
}
