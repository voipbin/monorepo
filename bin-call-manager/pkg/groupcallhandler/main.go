package groupcallhandler

//go:generate mockgen -package groupcallhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-call-manager/models/common"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	cucustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

// GroupcallHandler is interface for service handle
type GroupcallHandler interface {
	// SetConnectHandler sets the handler which releases the caller of a connect whose legs have all ended.
	SetConnectHandler(connectHandler connecthandler.ConnectHandler)
	// SetPushRingHandler sets the handler which rings the Talk app of an agent by push.
	SetPushRingHandler(pushRingHandler pushringhandler.PushRingHandler)

	// PushRingEnded evaluates the groupcall of a push ring which ended without an answer of the app.
	PushRingEnded(ctx context.Context, r *pushring.GroupRing, forced bool)
	// PushRingAddCall adds the call of an app which accepts a push to the groupcall.
	PushRingAddCall(ctx context.Context, groupcallID uuid.UUID, callID uuid.UUID) (*groupcall.Groupcall, error)

	Get(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error)
	List(ctx context.Context, size uint64, token string, filters map[groupcall.Field]any) ([]*groupcall.Groupcall, error)
	UpdateAnswerCallID(ctx context.Context, id uuid.UUID, callID uuid.UUID) (*groupcall.Groupcall, error)
	Delete(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error)

	Start(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		flowID uuid.UUID,
		source *commonaddress.Address,
		destinations []commonaddress.Address,
		masterCallID uuid.UUID,
		masterGroupcallID uuid.UUID,
		ringMethod groupcall.RingMethod,
		answerMethod groupcall.AnswerMethod,
		anonymous string,
		variables map[string]string,
		dialTimeout int,
	) (*groupcall.Groupcall, error)
	AnswerCall(ctx context.Context, groupcallID uuid.UUID, answerCallID uuid.UUID) error
	AnswerGroupcall(ctx context.Context, id uuid.UUID, answerGroupcallID uuid.UUID) (*groupcall.Groupcall, error)
	Hangingup(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error)
	HangupOthers(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error)

	HangupCall(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error)
	HangupGroupcall(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error)

	IsGroupcallTypeAddress(destination *commonaddress.Address) bool

	EventCUCustomerDeleted(ctx context.Context, cu *cucustomer.Customer) error
}

// groupcallHandler structure for service handle
type groupcallHandler struct {
	utilHandler   utilhandler.UtilHandler
	reqHandler    requesthandler.RequestHandler
	db            dbhandler.DBHandler
	notifyHandler notifyhandler.NotifyHandler

	connectHandler  connecthandler.ConnectHandler   // nil: no connect is released early
	pushRingHandler pushringhandler.PushRingHandler // nil: nothing is pushed
}

func (h *groupcallHandler) SetConnectHandler(connectHandler connecthandler.ConnectHandler) {
	h.connectHandler = connectHandler
}

var (
	metricsNamespace = commonoutline.GetMetricNameSpace(common.Servicename)

	promGroupcallCreateTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "groupcall_create_total",
			Help:      "Total number of created call direction with type.",
		},
	)
)

func init() {
	prometheus.MustRegister(
		promGroupcallCreateTotal,
	)
}

// NewGroupcallHandler returns new service handler
func NewGroupcallHandler(
	requestHandler requesthandler.RequestHandler,
	notifyHandler notifyhandler.NotifyHandler,
	db dbhandler.DBHandler,
) GroupcallHandler {

	h := &groupcallHandler{
		utilHandler:   utilhandler.NewUtilHandler(),
		reqHandler:    requestHandler,
		notifyHandler: notifyHandler,
		db:            db,
	}

	return h
}

func getKeys(m map[uuid.UUID]*commonaddress.Address) []uuid.UUID {
	keys := make([]uuid.UUID, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}
