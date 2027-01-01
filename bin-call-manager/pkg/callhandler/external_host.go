package callhandler

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"monorepo/bin-common-handler/pkg/netguard"

	"monorepo/bin-call-manager/models/externalmedia"
)

const (
	externalHostResolveTimeout = 2 * time.Second

	// externalHostIncoming is the external_host of a websocket connection that Asterisk waits for.
	externalHostIncoming = "INCOMING"
	// connectionTypeServer is the connection type for which Asterisk accepts an empty external_host.
	connectionTypeServer = "server"
)

// checkExternalHost judges the external_host of a flow and returns the value to give to Asterisk.
//
// For the websocket transport the value names a connection and not an address, so only INCOMING is
// accepted. For every other transport the value is host:port. The host is resolved here and the
// returned value holds the IP address, so that Asterisk connects to the address that has been judged.
func (h *callHandler) checkExternalHost(ctx context.Context, externalHost string, transport string, connectionType string) (string, error) {
	if strings.EqualFold(transport, string(externalmedia.TransportWebsocket)) {
		if externalHost == externalHostIncoming || (externalHost == "" && connectionType == connectionTypeServer) {
			return externalHost, nil
		}
		return "", fmt.Errorf("the external host of the websocket transport must be %s", externalHostIncoming)
	}

	host, port, err := net.SplitHostPort(externalHost)
	if err != nil {
		return "", fmt.Errorf("the external host must be host:port: %w", err)
	}
	if n, errPort := strconv.Atoi(port); errPort != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("the port of the external host is not valid")
	}

	var resolver netguard.Resolver = net.DefaultResolver
	if h.hostResolver != nil {
		resolver = h.hostResolver
	}

	ctx, cancel := context.WithTimeout(ctx, externalHostResolveTimeout)
	defer cancel()

	addrs, err := netguard.Resolve(ctx, resolver, host)
	if err != nil {
		return "", fmt.Errorf("the external host is refused: %w", err)
	}

	return net.JoinHostPort(addrs[0].String(), port), nil
}
