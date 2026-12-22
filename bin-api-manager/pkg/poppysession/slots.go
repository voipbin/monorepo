package poppysession

import (
	"context"
	"sync"

	"monorepo/bin-api-manager/models/poppy"
)

// limiter bounds the number of agent lookups that run at the same time:
// by class (a lookup of an agent without a record, the refresh of a record), and by host of the client id.
type limiter struct {
	newSlots     chan struct{}
	refreshSlots chan struct{}
	hostLimit    int

	mu    sync.Mutex
	hosts map[string]*hostSlot
}

type hostSlot struct {
	ch   chan struct{}
	refs int
}

func newLimiter(newSlots, refreshSlots, hostLimit int) *limiter {
	return &limiter{
		newSlots:     make(chan struct{}, newSlots),
		refreshSlots: make(chan struct{}, refreshSlots),
		hostLimit:    hostLimit,
		hosts:        map[string]*hostSlot{},
	}
}

func (l *limiter) hostGet(host string) *hostSlot {
	l.mu.Lock()
	defer l.mu.Unlock()

	hs, ok := l.hosts[host]
	if !ok {
		hs = &hostSlot{ch: make(chan struct{}, l.hostLimit)}
		l.hosts[host] = hs
	}
	hs.refs++

	return hs
}

func (l *limiter) hostPut(host string, hs *hostSlot) {
	l.mu.Lock()
	defer l.mu.Unlock()

	hs.refs--
	if hs.refs == 0 {
		delete(l.hosts, host)
	}
}

// acquire takes a host slot and then a class slot, both before the deadline of ctx.
// It returns poppy.ErrBusy when ctx ends first. The release function returns both slots in the reverse order.
func (l *limiter) acquire(ctx context.Context, host string, refresh bool) (func(), error) {
	hs := l.hostGet(host)

	select {
	case hs.ch <- struct{}{}:
	case <-ctx.Done():
		l.hostPut(host, hs)
		return nil, poppy.ErrBusy
	}

	class := l.newSlots
	if refresh {
		class = l.refreshSlots
	}

	select {
	case class <- struct{}{}:
	case <-ctx.Done():
		<-hs.ch
		l.hostPut(host, hs)
		return nil, poppy.ErrBusy
	}

	return func() {
		<-class
		<-hs.ch
		l.hostPut(host, hs)
	}, nil
}

// hostCount returns the number of host entries (for tests).
func (l *limiter) hostCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.hosts)
}
