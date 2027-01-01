// Package traffichook defines how the gateway lets external extensions inspect
// client requests and replies.
//
// The package owns the contract and the rules for changed content. It knows
// nothing about plugin processes, and the extension host knows nothing about
// client protocols. Delivery adapters decide when a hook runs: a request hook
// runs before validation, content review, ownership checks, routing and
// pricing, and a reply hook runs at the last step before the client, after
// usage was taken from the upstream reply.
package traffichook
