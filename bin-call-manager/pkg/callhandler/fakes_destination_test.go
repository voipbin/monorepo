package callhandler

import (
	"context"
	"errors"
	"net/netip"
)

// fakeURLChecker is a playURLChecker without a network.
type fakeURLChecker struct {
	err  error
	urls []string
	then func() // runs while the urls are being checked
}

func (f *fakeURLChecker) Check(_ context.Context, urls []string) error {
	f.urls = urls
	if f.then != nil {
		f.then()
	}
	return f.err
}

// fakeHostResolver resolves the names it knows.
type fakeHostResolver struct {
	addrs map[string][]string
}

func (f *fakeHostResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	ips, ok := f.addrs[host]
	if !ok {
		return nil, errors.New("no such host")
	}

	res := []netip.Addr{}
	for _, ip := range ips {
		res = append(res, netip.MustParseAddr(ip))
	}
	return res, nil
}
