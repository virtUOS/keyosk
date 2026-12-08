// Package modelnotice works out which changes to a profile's models have
// lasted long enough to be announced to its users. It holds only the pure
// logic: the timings and the diff of a profile's models, with no store and no
// network. See docs/superpowers/specs/2026-12-04-model-change-notices-design.md.
package modelnotice
