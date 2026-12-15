package roster

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/youtube"
)

func channelOf(t *testing.T, deps Deps) int {
	t.Helper()
	reg := lateral.NewRegistry()
	Register(reg, AllEnabled(), deps)
	ev := lateral.CapturedEvent{SourceURL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}
	n := 0
	for _, s := range reg.Dispatch(context.Background(), ev) {
		cs, err := s.Probe(context.Background(), ev, lateral.ActiveContext{})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cs {
			if c.CandidateType == youtube.CandidateTypeChannel {
				n++
			}
		}
	}
	return n
}

// Deps.Authors reaches the strategies that may call their platform; with
// it unset lateral stays off the network and a capture without authors
// yields no channel.
func TestRegister_AuthorResolverIsOptInNetwork(t *testing.T) {
	if n := channelOf(t, Deps{}); n != 0 {
		t.Fatalf("no resolver: got %d channel candidates", n)
	}
	if n := channelOf(t, Deps{Authors: authorxtest.Resolver{T: t, Name: "youtube_watch"}}); n != 1 {
		t.Fatalf("with resolver: got %d channel candidates", n)
	}
}
