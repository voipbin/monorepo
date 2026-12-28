package connecthandler_test

import (
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-call-manager/pkg/connecthandler"
)

type connectWiring struct{ h connecthandler.ConnectHandler }

func (c connectWiring) wait() { c.h.Wait() }

func wireConnect(w *world, req *requesthandler.MockRequestHandler) connectWiring {
	h := connecthandler.NewConnectHandler(req, w.db, w.cache, w.channelH, w.confbH, nil)
	w.callH.SetConnectHandler(h)
	w.gcH.SetConnectHandler(h)
	return connectWiring{h: h}
}
