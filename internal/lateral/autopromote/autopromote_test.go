package autopromote

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

type fakePromoter struct {
	calls []string
	err   error
}

func (f *fakePromoter) PromoteLateralCandidate(_ context.Context, id string) (*dpkmsclient.LateralPromotion, error) {
	f.calls = append(f.calls, id)
	if f.err != nil {
		return nil, f.err
	}
	return &dpkmsclient.LateralPromotion{EntitySlug: "x.profile.jack"}, nil
}

func res(state string, n int) *dpkmsclient.LateralCandidateResult {
	return &dpkmsclient.LateralCandidateResult{CandidateID: "c1", Edge: "discovered_by", State: state, Discoveries: n}
}

func logger() (*slog.Logger, *bytes.Buffer) {
	var b bytes.Buffer
	return slog.New(slog.NewTextHandler(&b, &slog.HandlerOptions{Level: slog.LevelDebug})), &b
}

func TestApply_PromotesAtTheThresholdAndLogsIt(t *testing.T) {
	p := &fakePromoter{}
	l, buf := logger()
	out, err := Apply(context.Background(), p, res("probationary", 2), "x/profile/jack", 2, l)
	if err != nil || !out.Promoted || out.EntitySlug != "x.profile.jack" || len(p.calls) != 1 || p.calls[0] != "c1" {
		t.Fatalf("out %+v calls %v err %v", out, p.calls, err)
	}
	for _, want := range []string{"lateral.candidate.auto_promoted", "candidate_id=c1", "identity_key=x/profile/jack", "discoveries=2"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log %q lacks %q", buf.String(), want)
		}
	}
}

func TestApply_BelowThresholdDoesNotPromote(t *testing.T) {
	p := &fakePromoter{}
	l, _ := logger()
	for _, n := range []int{0, 1} {
		out, err := Apply(context.Background(), p, res("probationary", n), "k", 2, l)
		if err != nil || out.Promoted || len(p.calls) != 0 {
			t.Fatalf("n=%d: out %+v calls %v err %v", n, out, p.calls, err)
		}
	}
}

func TestApply_ConfigurableThreshold(t *testing.T) {
	l, _ := logger()
	p := &fakePromoter{}
	if out, _ := Apply(context.Background(), p, res("probationary", 2), "k", 3, l); out.Promoted {
		t.Fatal("promoted below a raised threshold")
	}
	if out, _ := Apply(context.Background(), p, res("probationary", 3), "k", 3, l); !out.Promoted {
		t.Fatal("not promoted at a raised threshold")
	}
	p = &fakePromoter{}
	if out, _ := Apply(context.Background(), p, res("probationary", 9), "k", 0, l); out.Promoted || len(p.calls) != 0 {
		t.Fatal("threshold 0 must disable auto-promotion")
	}
}

func TestApply_NonProbationaryIsSilent(t *testing.T) {
	l, buf := logger()
	for _, st := range []string{"promoted", "expired", "rejected", "cold", ""} {
		p := &fakePromoter{}
		out, err := Apply(context.Background(), p, res(st, 5), "k", 2, l)
		if err != nil || out.Promoted || len(p.calls) != 0 {
			t.Fatalf("state %q: out %+v calls %v err %v", st, out, p.calls, err)
		}
	}
	if buf.Len() != 0 {
		t.Fatalf("logged for non-probationary: %s", buf)
	}
}

func TestApply_NoCandidateIsSilent(t *testing.T) {
	p := &fakePromoter{}
	l, _ := logger()
	out, err := Apply(context.Background(), p, &dpkmsclient.LateralCandidateResult{Edge: "refers_to_canonical"}, "", 2, l)
	if err != nil || out.Promoted || len(p.calls) != 0 {
		t.Fatalf("out %+v err %v", out, err)
	}
}

func TestApply_ClashIsWarnedNotFatal(t *testing.T) {
	p := &fakePromoter{err: &dpkmsclient.RemoteError{StatusCode: http.StatusConflict, Message: "slug taken"}}
	l, buf := logger()
	out, err := Apply(context.Background(), p, res("probationary", 2), "k", 2, l)
	if err != nil || out.Promoted || !out.Conflict {
		t.Fatalf("out %+v err %v", out, err)
	}
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("no warn: %s", buf)
	}
}

func TestApply_OtherErrorsAreReturned(t *testing.T) {
	p := &fakePromoter{err: errors.New("boom")}
	l, _ := logger()
	if _, err := Apply(context.Background(), p, res("probationary", 2), "k", 2, l); err == nil {
		t.Fatal("transport error swallowed")
	}
}
