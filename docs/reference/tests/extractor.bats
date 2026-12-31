#!/usr/bin/env bats
# Regression + coverage tests for docs/reference/extractor.sh.
#
# extractor.sh had no test coverage at all before this file. It has been the
# source of two real, silently-wrong-output bugs found via manual
# investigation rather than an automated check:
#   - PR #1215: an awk range pattern (`/open/,/close/`) never closes on an
#     inline/empty Go slice literal (e.g. `subscribeTargets := []string{}`),
#     scanning past it into unrelated code. Fixed via brace/paren-depth
#     tracking (extract_brace_block, and the parallel METRICS section fix).
#   - VOIP-1411 (this PR): the Pattern-3 open-regex used gawk-only `\s`
#     whitespace shorthand, silently matching nothing under mawk.
# Both failure modes share a signature: the script still exits 0 and still
# prints "Written: ...json", but the JSON content is wrong. That's exactly
# the kind of bug a human skimming a diff or a "did it run" CI check won't
# catch - only asserting on the actual extracted values does. This suite
# covers the extraction patterns that share that risk (any brace/paren-depth
# scan, or any dynamic-regex-in-awk delivery), plus lighter smoke coverage
# of the remaining sections for completeness.
#
# Not covered here: every combination of the class-exemption matrix in the
# "Missing fields" section - it doesn't share the depth-tracking/dynamic-regex
# risk this suite targets, and a couple of representative cases are enough to
# catch a structural regression in that logic.

load 'test_helper'

setup() {
    setup_extractor_test_env
}

teardown() {
    teardown_extractor_test_env
}

# --- Events subscribed: pkg/subscribehandler/main.go, var topicPatterns = ... ---

@test "topicPatterns: an inline literal yields its pattern, not garbage scraped from surrounding code (PR #1215 regression)" {
    add_service_class "svc-inline" "A"
    write_fixture_file "svc-inline/pkg/subscribehandler/main.go" <<'EOF'
package subscribehandler

var topicPatterns = []string{"#"}

func Run() error {
	return fmt.Errorf("not a pattern")
}
EOF

    run run_extractor "svc-inline"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-inline" '.events_subscribed')"
    [ "$result" = '[{"pattern_symbol":"#"}]' ]
}

@test "topicPatterns: a multi-line list yields one entry per pattern and skips comments, under mawk too (VOIP-1411 regression)" {
    use_mawk
    add_service_class "svc-multi" "A"
    write_fixture_file "svc-multi/pkg/subscribehandler/main.go" <<'EOF'
package subscribehandler

var topicPatterns = []string{
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmcall.EventTypeCallHangup),

	// a comment with a "quoted" word
	eventtopic.PatternForEventType(publisherTalkManager, tkmessage.EventTypeMessageCreated),
}

func Run() error {
	return fmt.Errorf("not a pattern")
}
EOF

    run run_extractor "svc-multi"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-multi" '[.events_subscribed[].pattern_symbol]')"
    [ "$result" = '["ServiceNameCallManager, cmcall.EventTypeCallHangup","publisherTalkManager, tkmessage.EventTypeMessageCreated"]' ]
}

@test "topicPatterns: a subscribehandler without topicPatterns produces an empty list and is flagged missing" {
    add_service_class "svc-none" "A"
    write_fixture_file "svc-none/pkg/subscribehandler/main.go" <<'EOF'
package subscribehandler

func Run() error {
	return nil
}
EOF

    run run_extractor "svc-none"
    [ "$status" -eq 0 ]

    [ "$(extracted_json_field "svc-none" '.events_subscribed')" = "[]" ]
    [ "$(extracted_json_field "svc-none" '.missing_fields | index("events_subscribed") != null')" = "true" ]
}

# --- Events published: own event constants that the code uses ---------------

@test "events_published: finds constants passed directly, through a helper, a map and an import alias; skips unused, received and commented ones" {
    add_service_class "svc-pub" "A"
    write_fixture_file "svc-pub/models/widget/event.go" <<'EOF'
package widget

const (
	EventTypeWidgetCreated string = "widget_created" // created
	EventTypeWidgetUpdated string = "widget_updated"
	EventTypeWidgetRinging string = "widget_ringing"
	EventTypeWidgetUnused  string = "widget_unused"
	EventTypeWidgetComment string = "widget_comment"
)
EOF
    write_fixture_file "svc-pub/models/gadget/main.go" <<'EOF'
package gadget

const EventTypeGadgetDied = "gadget_died"

const EventTypeVendorStart EventType = "Vendor_Start"
EOF
    write_fixture_file "svc-pub/pkg/widgethandler/db.go" <<'EOF'
package widgethandler

func run() {
	h.notifyHandler.PublishWebhookEvent(ctx, id, widget.EventTypeWidgetCreated, res)
	h.publishWidget(ctx, widget.EventTypeWidgetUpdated, res)
	m := map[string]string{"ringing": widget.EventTypeWidgetRinging}
	h.notifyHandler.PublishEvent(
		ctx,
		smgadget.EventTypeGadgetDied,
		res,
	)
	use(gadget.EventTypeVendorStart)
	// h.notifyHandler.PublishEvent(ctx, widget.EventTypeWidgetComment, res)
}
EOF
    write_fixture_file "svc-pub/pkg/subscribehandler/main.go" <<'EOF'
package subscribehandler

func run() {
	use(widget.EventTypeWidgetUnused)
}
EOF

    run run_extractor "svc-pub"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-pub" '[.events_published[].event_type_symbol] | sort')"
    [ "$result" = '["gadget.EventTypeGadgetDied","widget.EventTypeWidgetCreated","widget.EventTypeWidgetRinging","widget.EventTypeWidgetUpdated"]' ]
}

# --- Prometheus metrics: scoped to prometheus.New*/promauto.New* calls -----

@test "metrics: Name inside a prometheus.NewCounterVec(...) call is captured" {
    add_service_class "svc-metrics" "A"
    write_fixture_file "svc-metrics/pkg/somehandler/metrics.go" <<'EOF'
package somehandler

var (
	promCallCreateTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "call_create_total",
			Help: "Total number of calls created.",
		},
		[]string{"status"},
	)
)
EOF

    run run_extractor "svc-metrics"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-metrics" '.metrics')"
    [ "$result" = '[{"name":"call_create_total"}]' ]
}

@test "metrics: a Name field on an unrelated struct (not inside prometheus.New*) is NOT captured (false-positive regression)" {
    add_service_class "svc-metrics-fp" "A"
    write_fixture_file "svc-metrics-fp/pkg/somehandler/provisioning.go" <<'EOF'
package somehandler

type entry struct {
	Name  string
	Value string
}

var entries = []entry{
	{Name: "domain", Value: "example.com"},
	{Name: "username", Value: "1001"},
}
EOF

    run run_extractor "svc-metrics-fp"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-metrics-fp" '.metrics')"
    [ "$result" = "[]" ]
}

@test "metrics: a real metric and an unrelated Name-bearing struct in the same file only extracts the real metric (direct repro of the bin-api-manager bug)" {
    add_service_class "svc-metrics-mixed" "A"
    write_fixture_file "svc-metrics-mixed/pkg/somehandler/main.go" <<'EOF'
package somehandler

var (
	promAuthDelegateTokenIssuedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "auth_delegate_token_issued_total",
		Help: "Total number of delegate tokens issued.",
	})
)

type provisioningEntry struct {
	Name  string
	Value string
}

var provisioningEntries = []provisioningEntry{
	{Name: "passwd", Value: "secret"},
	{Name: "realm", Value: "example.com"},
}
EOF

    run run_extractor "svc-metrics-mixed"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-metrics-mixed" '.metrics')"
    [ "$result" = '[{"name":"auth_delegate_token_issued_total"}]' ]
}

@test "metrics: multiple prometheus.New* calls across multiple files are all captured, deduped, and sorted" {
    add_service_class "svc-metrics-multi" "A"
    write_fixture_file "svc-metrics-multi/pkg/handlera/main.go" <<'EOF'
package handlera

var promB = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "b_total",
})
EOF
    write_fixture_file "svc-metrics-multi/pkg/handlerb/main.go" <<'EOF'
package handlerb

var promA = prometheus.NewHistogram(prometheus.HistogramOpts{
	Name: "a_duration_seconds",
})
EOF

    run run_extractor "svc-metrics-multi"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-metrics-multi" '[.metrics[].name]')"
    [ "$result" = '["a_duration_seconds","b_total"]' ]
}

@test "metrics: metrics registered in lib/ and models/ are captured" {
    add_service_class "svc-metrics-dirs" "A"
    write_fixture_file "svc-metrics-dirs/lib/middleware/main.go" <<'EOF'
package middleware

var promA = promauto.NewCounter(prometheus.CounterOpts{
	Name: "lib_total",
})
EOF
    write_fixture_file "svc-metrics-dirs/models/widget/metrics.go" <<'EOF'
package widget

var promB = promauto.NewCounter(prometheus.CounterOpts{
	Name: "models_total",
})
EOF

    run run_extractor "svc-metrics-dirs"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-metrics-dirs" '[.metrics[].name]')"
    [ "$result" = '["lib_total","models_total"]' ]
}

# --- Lighter smoke coverage: routing / config / dependencies ---------------

@test "routing: extracts regexp.MustCompile patterns from listenhandler, collapsing a + var + interpolation into {{UUID}}" {
    add_service_class "svc-routing" "A"
    write_fixture_file "svc-routing/pkg/listenhandler/main.go" <<'EOF'
package listenhandler

var regV1CallsGet = regexp.MustCompile("/v1/calls$")
var regV1CallsIDGet = regexp.MustCompile("/v1/calls/" + id + "$")
EOF

    run run_extractor "svc-routing"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-routing" '[.routing_table[].pattern] | sort')"
    [ "$result" = '["/v1/calls$","/v1/calls/{{UUID}}$"]' ]
}

@test "routing: skips commented-out routes and non-path regexes, names regAny, keeps a trailing variable" {
    add_service_class "svc-routing-skip" "A"
    write_fixture_file "svc-routing-skip/pkg/listenhandler/main.go" <<'EOF'
package listenhandler

var (
	// regV1Old = regexp.MustCompile("/v1/old/" + regAny + "$")
	regexAddress = regexp.MustCompile(`[^\s<>]+@[^\s<>]+`)
	regV1Name    = regexp.MustCompile("/v1/names/" + regAny + `(\?.*)?$`)
	regV1Item    = regexp.MustCompile("/v1/items/" + regUUID)
	regAMI       = regexp.MustCompile(`^/ami/`)
)
EOF

    run run_extractor "svc-routing-skip"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-routing-skip" '[.routing_table[].pattern]')"
    [ "$result" = '["/v1/names/{{ANY}}(\\?.*)?$","/v1/items/{{UUID}}","^/ami/"]' ]
}

@test "config: a flag registered twice is listed once" {
    add_service_class "svc-config-dup" "A"
    write_fixture_file "svc-config-dup/internal/config/main.go" <<'EOF'
package config

func Init(f *pflag.FlagSet) {
	f.String("redis_address", "", "redis address")
	f.String("database_dsn", "", "database DSN")
}

func InitControl(cmd *cobra.Command) {
	cmd.Flags().String("redis_address", "", "redis address")
}
EOF

    run run_extractor "svc-config-dup"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-config-dup" '[.config_vars[].flag]')"
    [ "$result" = '["redis_address","database_dsn"]' ]
}

@test "config: falls back to standard library flags in cmd/*/main.go" {
    add_service_class "svc-config-flag" "A2"
    write_fixture_file "svc-config-flag/cmd/svc-config-flag/main.go" <<'EOF'
package main

func main() {
	queue := flag.String("queue", "", "Target queue name")
	timeoutMs := flag.Int("timeout", 5000, "Timeout in milliseconds")
}
EOF

    run run_extractor "svc-config-flag"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-config-flag" '[.config_vars[].flag]')"
    [ "$result" = '["queue","timeout"]' ]
    [ "$(extracted_json_field "svc-config-flag" '.missing_fields')" = "[]" ]
}

@test "config: extracts pflag flag registrations from internal/config" {
    add_service_class "svc-config" "A"
    write_fixture_file "svc-config/internal/config/main.go" <<'EOF'
package config

func Init(f *pflag.FlagSet) {
	f.String("database_dsn", "", "database DSN")
	f.Int("redis_database", 0, "redis database index")
	f.Float64("rate_limit_rps", 10, "rate limit")
	f.String("log_level", "info", "log level")
}
EOF
    # sorts before main.go: the tests of the package must not be read instead of it
    write_fixture_file "svc-config/internal/config/load_test.go" <<'EOF'
package config
EOF

    run run_extractor "svc-config"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-config" '[.config_vars[].flag] | sort')"
    [ "$result" = '["database_dsn","log_level","rate_limit_rps","redis_database"]' ]
}

@test "dependencies: extracts go.mod replace directives" {
    add_service_class "svc-deps" "A"
    write_fixture_file "svc-deps/go.mod" <<'EOF'
module monorepo/svc-deps

go 1.22

require monorepo/bin-common-handler v0.0.0

replace monorepo/bin-common-handler => ../bin-common-handler
EOF

    run run_extractor "svc-deps"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-deps" '.dependencies')"
    [ "$result" = '[{"module_path":"monorepo/bin-common-handler","local_path":"../bin-common-handler"}]' ]
}

# --- Class lookup and missing_fields exemptions -----------------------------

@test "class lookup: reads the service's class from the taxonomy table" {
    add_service_class "svc-class-lookup" "A2" "event-driven worker"

    run run_extractor "svc-class-lookup"
    [ "$status" -eq 0 ]
    [[ "$output" == *"Class: A2"* ]]

    result="$(extracted_json_field "svc-class-lookup" '.service_class')"
    [ "$result" = '"A2"' ]
}

@test "class lookup: a service that is not in the taxonomy table fails with a message and writes no file" {
    run run_extractor "svc-unknown"
    [ "$status" -ne 0 ]
    [[ "$output" == *"svc-unknown is not in docs/reference/service-taxonomy.md"* ]]
    [ ! -e "$(extracted_json_path "svc-unknown")" ]
}

@test "missing_fields: Class A service with no routing table is flagged missing, and only that" {
    add_service_class "svc-missing-routing" "A"
    write_fixture_file "svc-missing-routing/go.mod" <<'EOF'
module monorepo/svc-missing-routing
go 1.22
EOF
    # Give the fixture a populated config_vars source so config_vars isn't
    # ALSO flagged missing - otherwise a substring check on "routing_table"
    # would still pass even if the routing_table exemption logic were
    # broken and flagging everything, pinning nothing.
    write_fixture_file "svc-missing-routing/internal/config/main.go" <<'EOF'
package config

func Init(f *pflag.FlagSet) {
	f.String("database_dsn", "", "database DSN")
}
EOF

    run run_extractor "svc-missing-routing"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-missing-routing" '.missing_fields')"
    [ "$result" = '["routing_table"]' ]
}

@test "missing_fields: Class C (shared library) service is exempt from all missing-field checks" {
    add_service_class "svc-shared-lib" "C"

    run run_extractor "svc-shared-lib"
    [ "$status" -eq 0 ]

    result="$(extracted_json_field "svc-shared-lib" '.missing_fields')"
    [ "$result" = "[]" ]
}

# --- Usage -------------------------------------------------------------------

@test "usage: exits non-zero with no service-dir argument" {
    run bash "$EXTRACTOR_SH"
    [ "$status" -ne 0 ]
    [[ "$output" == *"Usage:"* ]]
}
