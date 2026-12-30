// Package moderation owns scoped content audit decisions, credential health,
// queued observations and risk actions. Transport and storage are ports supplied
// by adapters; the core does not import provider platform implementations.
//
// config.go publishes immutable runtime settings. pikeway_engines.go and
// pikeway_engine_updates.go preserve independent OpenAI and TypeSafe profiles;
// pikeway_typesafe.go evaluates versioned text judgments through AuditTransport.
// audit.go aggregates partial unit outcomes without treating unaudited images as
// safe. service.go retains actual actor attribution and NoMediaRetention, while
// queue.go owns admission, deferred records and shutdown draining.
package moderation
