// Package completion freezes gateway observations, prices measured usage, and submits settlement and usage records.
//
// Start here:
//   - record.go: coordinates inclusive or disjoint usage pricing, settlement, and logging.
//   - snapshot.go: detaches request identities and observations before asynchronous work.
//   - submission.go: hands completed requests to the bounded worker queue.
//
// File groups:
//   - record*.go, pricing.go, and pikeway_inclusive_usage.go: normalize pricing inputs and retain cache lifetimes.
//   - settlement.go, effects.go, and usage_writer.go: apply financial results and persist measured usage.
//   - snapshot.go, log_snapshot.go, context.go, and request_identity.go: preserve immutable completion evidence.
//   - submission.go and worker.go: manage completion admission, execution, and shutdown.
//   - normalize.go: reconciles result identities and usage before pricing.
package completion
