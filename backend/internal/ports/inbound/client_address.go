package inbound

import (
	"context"
	"net/netip"
)

type clientAddressKey struct{}

// WithClientAddress carries the address of the client a request came from,
// as the delivery adapter determined it under its trusted-proxy rule. An
// invalid address means the adapter could not determine one; enterprise IP
// allowlists then refuse the request.
func WithClientAddress(ctx context.Context, address netip.Addr) context.Context {
	return context.WithValue(ctx, clientAddressKey{}, clientAddress{address: address, set: true})
}

type clientAddress struct {
	address netip.Addr
	set     bool
}

// ClientAddress answers the request's client address. set is false when no
// delivery adapter named one: a trusted worker or a host event, which is not
// a person's network request.
func ClientAddress(ctx context.Context) (address netip.Addr, set bool) {
	value, _ := ctx.Value(clientAddressKey{}).(clientAddress)
	return value.address, value.set
}
