package callhandler

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-call-manager/models/dialspec"
)

// dialTarget carries per-attempt dial parameters resolved at channel-creation time.
// Each call to createChannelOutgoing produces a fresh dialTarget, so failover
// to a different provider automatically picks up the new provider's Codecs.
type dialTarget struct {
	URI         string
	TechHeaders map[string]string
	Spec        *dialspec.DialSpec // provider path only: the shared dial spec (see BuildDialSpec); nil for SIP paths
	Codecs      string             // provider codec list; empty = no constraint
	ProviderID  uuid.UUID          // uuid.Nil for non-provider (SIP) paths
}
