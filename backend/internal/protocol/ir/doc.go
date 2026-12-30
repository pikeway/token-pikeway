// Package ir defines protocol-neutral requests, responses, stream events, and
// endpoint capabilities for codecs and cross-protocol conversion.
//
// Start here:
//   - request.go: ordered messages, content parts, and tool declarations.
//   - event.go: streaming response events and their payloads.
//   - validate.go: structural validation of requests, responses, and events.
//
// File groups:
//   - response.go, usage.go, image.go: buffered output, usage, and image options.
//   - dialect.go, pikeway_compatibility.go: caller-supplied endpoint capabilities and conversion options.
//   - sequencer.go, accumulator.go: stream ordering and response accumulation.
//   - link.go, tool_name.go: tool correlation and protocol name constraints.
//   - token.go: reasoning continuity envelopes.
//   - loss.go, essence.go: conversion losses and semantic comparison values.
package ir
