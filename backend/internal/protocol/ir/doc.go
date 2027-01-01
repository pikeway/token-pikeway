// Package ir defines the protocol-neutral representation shared by every wire
// codec and the cross-protocol conversion engine. A Request holds ordered
// Messages of tagged Parts, a Response holds one buffered reply, and an Event
// sequence holds the streaming form of that reply.
//
// Codecs own wire formats, while package convert owns pipeline order, replay
// token scheme assignment, and target defaults. This package performs no I/O
// and reads no process configuration: endpoint limits arrive as Dialect values,
// and clocks and ID generators arrive as Runtime callbacks.
//
// Values keep these properties:
//   - A valid Part populates only the payload branch selected by its Kind.
//   - Unmodeled JSON members stay in Extra and single-protocol items in OpaqueItem,
//     both labeled with their origin protocol. Encoders report what they drop,
//     approximate, or move as Loss records.
//   - A valid stream has one leading response_start, at most one open Part,
//     contiguous indices, complete part_end snapshots, and one terminal event.
//   - Usage input, cache-read, and cache-write buckets never overlap; Output
//     includes Reasoning.
//   - Clone methods detach mutable state for attempt-local rewrites. Media.Bytes
//     is immutable and remains shared between copies.
//
// Start here:
//   - request.go: defines Request, Message, Part, and tool types with their extension containers.
//   - event.go: defines the streaming Event model and its payloads.
//   - validate.go: enforces the structural rules for requests, responses, and streams.
//
// File groups:
//   - response.go, usage.go, image.go, search.go: buffered replies, token buckets, image options and results, and standalone search evidence.
//   - sequencer.go, accumulator.go: ordering of interleaved upstream parts and folding of events into a Response.
//   - dialect.go, pikeway_compatibility.go: endpoint capabilities, client view and runtime callbacks, and caller-supplied conversion options.
//   - link.go, tool_name.go: tool result correlation, namespace flattening, and shared tool-lowering constants.
//   - token.go: trc1 envelopes that carry reasoning continuity tokens through client protocols.
//   - loss.go, essence.go: loss records and the semantic summaries that conversion law tests compare against them.
package ir
