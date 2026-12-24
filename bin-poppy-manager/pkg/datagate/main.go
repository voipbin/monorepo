// Package datagate holds the service back until the rows of bin-webchat-manager were copied into its tables.
// Before that nothing is written: a row written first would make the copy fail, and a read would miss data.
package datagate

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"

	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

// Gate tells whether the service may work on its tables.
type Gate struct {
	db    dbhandler.DBHandler
	ready atomic.Bool
}

// NewGate returns a closed gate.
func NewGate(db dbhandler.DBHandler) *Gate {
	return &Gate{db: db}
}

// Ready reports whether the rows were copied. While the gate is closed it reads the marker on every call, so
// that an instance serves as soon as any instance committed the copy. A marker that can not be read keeps the
// gate closed.
func (g *Gate) Ready(ctx context.Context) bool {
	if g.ready.Load() {
		return true
	}

	done, err := g.db.DataImportDone(ctx)
	if err != nil {
		logrus.WithField("func", "Ready").Errorf("Could not read the data import state. err: %v", err)
		return false
	}
	if done {
		g.ready.Store(true)
	}

	return done
}

// Run tries the copy until it is done and opens the gate. It reports whether this instance copied the rows.
// It returns an error only when the context ended first.
func (g *Gate) Run(ctx context.Context, interval time.Duration) (bool, error) {
	log := logrus.WithField("func", "Run")

	for {
		res, err := g.db.DataImport(ctx)
		if err == nil {
			g.ready.Store(true)
			if res.Copied {
				log.WithField("rows", res.Rows).Info("Copied the Poppy data of webchat-manager.")
			} else {
				log.Info("The Poppy data of webchat-manager was copied before.")
			}
			return res.Copied, nil
		}
		log.Warnf("Could not copy the Poppy data of webchat-manager. It is tried again. err: %v", err)

		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(interval):
		}
	}
}
