//go:build !agentdeck_acceptance

// Package readset observes source reads only in explicitly instrumented builds.
package readset

import (
	"context"
	"io"
)

const Enabled = false

type Reason struct{}

func Why(found, revision, replay, late bool, offset int64) Reason                  { return Reason{} }
func With(ctx context.Context, domain, path string, reason Reason) context.Context { return ctx }
func Reader(r io.Reader, domain, path, phase, reason string) io.Reader             { return r }
func At(r io.ReaderAt, domain, path, reason string) io.ReaderAt                    { return r }
func Body(ctx context.Context, r io.Reader, path string, prior int64, verify, measured bool, reason string) io.Reader {
	return r
}
func Proof(ctx context.Context, r io.Reader, path, reason string) io.Reader { return r }
func Domain(context.Context) string                                         { return "" }
func Replica(ctx context.Context, path string) context.Context              { return ctx }
func Journal(r io.Reader, path string) io.Reader                            { return r }

func ResolvePrefix(io.Reader, bool)                                    {}
func SessionReason(rebuild, found, revision bool, offset int64) Reason { return Reason{} }
