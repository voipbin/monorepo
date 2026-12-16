// Package stasismetric measures the stages of the StasisStart event handling (VOIP-1794).
//
// The stages have two levels. The stages of level "top" are the steps of arieventhandler.EventHandlerStasisStart and
// do not overlap each other. The stages of level "sub" are steps inside the "context_start" stage that run in the call
// handler; they do not overlap each other either, so "context_start" minus the sum of the sub stages is the part that
// is not explained by them. A stage is observed each time it is reached, once per execution.
package stasismetric

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-call-manager/models/common"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// Stage is a stage of the StasisStart handling. The set of stages is fixed here, so the label has a fixed set of values.
type Stage string

// Stages of level top.
const (
	StageChannelGet    Stage = "channel_get"    // channelHandler.Get
	StageChannelUpdate Stage = "channel_update" // channelHandler.ARIStasisStart
	StageContextStart  Stage = "context_start"  // callHandler or confbridgeHandler ARIStasisStart
	StageErrorHangup   Stage = "error_hangup"   // each hangup on an error path of the event handler
)

// Stages of level sub (inside context_start).
const (
	StageDelayedHangupSet Stage = "delayed_hangup_set" // HangingUpWithDelay of the incoming and the outgoing start
	StageNumberLookup     Stage = "number_lookup"      // number list RPC of the incoming PSTN start
	StageCustomerValidate Stage = "customer_validate"  // ValidateCustomerStatusIncoming
	StageBalanceValidate  Stage = "balance_validate"   // ValidateCustomerBalance
	StageBridgeAdd        Stage = "bridge_add"         // addCallBridge of the outgoing start and of the flow start
	StageOwnerResolve     Stage = "owner_resolve"      // getAddressOwner
	StageActiveflowCreate Stage = "activeflow_create"  // flow activeflow create RPC
	StageCallCreate       Stage = "call_create"        // callHandler.Create
	StageVariablesSet     Stage = "variables_set"      // setVariablesCall
	StageActionNext       Stage = "action_next"        // ActionNext of the first action
	StageBridgeIDSet      Stage = "bridge_id_set"      // CallSetBridgeID of the outgoing start
	StageDial             Stage = "dial"               // channelHandler.Dial of the outgoing start
)

const (
	levelTop = "top"
	levelSub = "sub"
)

// levels maps every stage to its level label.
var levels = map[Stage]string{
	StageChannelGet:    levelTop,
	StageChannelUpdate: levelTop,
	StageContextStart:  levelTop,
	StageErrorHangup:   levelTop,

	StageDelayedHangupSet: levelSub,
	StageNumberLookup:     levelSub,
	StageCustomerValidate: levelSub,
	StageBalanceValidate:  levelSub,
	StageBridgeAdd:        levelSub,
	StageOwnerResolve:     levelSub,
	StageActiveflowCreate: levelSub,
	StageCallCreate:       levelSub,
	StageVariablesSet:     levelSub,
	StageActionNext:       levelSub,
	StageBridgeIDSet:      levelSub,
	StageDial:             levelSub,
}

var promStage = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Namespace: commonoutline.GetMetricNameSpace(common.Servicename),
		Name:      "stasis_start_stage_seconds",
		Help:      "Time of one stage of the StasisStart handling by level (top or sub) and stage.",
		Buckets: []float64{
			0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 3,
		},
	},
	[]string{"level", "stage"},
)

func init() {
	prometheus.MustRegister(promStage)
}

// Timer measures one stage. Create it with Start and call Done once when the stage ends.
type Timer struct {
	stage Stage
	start time.Time
}

// Start starts the timer of the given stage.
func Start(stage Stage) Timer {
	return Timer{stage: stage, start: time.Now()}
}

// Done observes the time since Start. A stage that is not in the fixed set is not observed.
func (t Timer) Done() {
	level, ok := levels[t.stage]
	if !ok {
		return
	}

	promStage.WithLabelValues(level, string(t.stage)).Observe(time.Since(t.start).Seconds())
}
