package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"log/slog"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Content dedup: a second identical request from one principal within
// DedupWindow is answered with the first one's job instead of running
// again. The key (dedup key v1, dedup_key.go) is computed only by the
// transport-facing entries (captures, SubmitAnalyze, EnqueueSubmission),
// never for in-process callers, and is stored only as an HMAC under a
// key drawn per process and kept in memory: a restart, or a second
// process, runs an identical request again instead of merging it.

const (
	// DedupWindow is how long an identical request is answered with the
	// earlier job.
	DedupWindow = 10 * time.Minute
	// dedupSweepEvery bounds how long a stored key outlives its window.
	dedupSweepEvery = time.Minute
	// DeduplicatedContent is AnalyzeResult.Deduplicated for a D1 answer.
	DeduplicatedContent = "content"
)

// dedupLocks is the number of stripes lookup and enqueue of one key
// serialise on.
const dedupLocks = 64

func newDedupHMACKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(fmt.Sprintf("dedup key: %v", err))
	}
	return k
}

// setDedupHMACKey replaces the process key; tests inject it.
func (s *Service) setDedupHMACKey(k []byte) {
	a := s.admit()
	a.mu.Lock()
	a.hmacKey = append([]byte(nil), k...)
	a.mu.Unlock()
}

// storedDedupKey is the value jobs.dedup_key holds for plain key:
// hex(HMAC-SHA256(k, key)).
func (a *admitter) storedDedupKey(plain string) string {
	a.mu.Lock()
	k := a.hmacKey
	a.mu.Unlock()
	m := hmac.New(sha256.New, k)
	m.Write([]byte(plain))
	return hex.EncodeToString(m.Sum(nil))
}

// lockDedupKey serialises lookup and enqueue of one principal's key, so
// concurrent identical submits enqueue one job.
func (a *admitter) lockDedupKey(principal, stored string) func() {
	h := fnv.New32a()
	h.Write([]byte(principal + ":" + stored))
	m := &a.dedupMu[h.Sum32()%dedupLocks]
	m.Lock()
	return m.Unlock
}

// dedupLookup is what contentDedup found for a request: the values to
// store on a new job (stored, resubmit), the lock to hold until the
// merge or the enqueue lands, key v1's answer (hit), and prev, the
// earlier job a merge would go into: key v1's job, or on a key v1 miss
// the newest job of the caller in the window with the request's
// resubmit key.
type dedupLookup struct {
	stored, resubmit string
	principal        string
	release          func()
	hit              *AnalyzeResult
	prev             *storage.Job
}

// contentDedup checks plain (the request's dedup key, "" for none) for
// the caller: hit is the earlier job's answer when one was created in
// the window, in any status; a failed or cancelled one is answered with
// its status, not re-run (dedupAnswer). With resubmitPlain (the
// request's resubmit key, "" for none), prev is that job, or on a miss
// the newest job of the caller in the window with the same content, for
// mergeResubmit.
// Lookup, merge and enqueue serialise on the resubmit key when there is
// one, else on the dedup key: never on both, since the lock stripes are
// not reentrant, and every request with one dedup key has one resubmit
// key. An unresolved caller gets no D1: such callers share one recorded
// principal.
func (s *Service) contentDedup(ctx context.Context, plain, resubmitPlain string, now time.Time) (dedupLookup, error) {
	none := dedupLookup{release: func() {}}
	if plain == "" {
		return none, nil
	}
	principal, _ := submittingPrincipal(ctx)
	if principal == storage.JobPrincipalUnresolved {
		return none, nil
	}
	a := s.admit()
	s.maybeSweepDedupKeys(ctx, now)
	d := dedupLookup{stored: a.storedDedupKey(plain), principal: principal}
	lockOn := d.stored
	if resubmitPlain != "" {
		d.resubmit = a.storedResubmitKey(resubmitPlain)
		lockOn = d.resubmit
	}
	d.release = a.lockDedupKey(principal, lockOn)
	fail := func(err error) (dedupLookup, error) {
		d.release()
		return none, fmt.Errorf("content dedup: %w", err)
	}
	prev, err := s.store.Jobs().FindByDedupKey(ctx, principal, d.stored, now.Add(-DedupWindow))
	if err != nil {
		return fail(err)
	}
	if prev != nil {
		if age := now.Sub(prev.CreatedAt); age < DedupWindow {
			s.noteDedupHit(ctx, principal, d.stored, prev.ID)
			if d.resubmit == "" {
				d.release()
				return dedupLookup{release: func() {}, hit: dedupAnswer(prev, age)}, nil
			}
			// Key v1 is over the normalised content: a new wording of
			// the same request hits it too, and may be merged.
			d.hit, d.prev = dedupAnswer(prev, age), prev
			return d, nil
		}
	}
	if d.resubmit != "" {
		prev, err := s.store.Jobs().FindByResubmitKey(ctx, principal, d.resubmit, now.Add(-DedupWindow))
		if err != nil {
			return fail(err)
		}
		if prev != nil && now.Sub(prev.CreatedAt) < DedupWindow {
			d.prev = prev
		}
	}
	return d, nil
}

// dedupAnswer is the answer to a request D1 matched to prev, age old.
// A failed or cancelled job is answered with its status and not re-run
// (Rerun false), as a no_replay resend of a failed job is: the caller
// learns its request ended without a result.
func dedupAnswer(prev *storage.Job, age time.Duration) *AnalyzeResult {
	res := &AnalyzeResult{JobID: prev.ID, Deduplicated: DeduplicatedContent, DuplicateAgeS: int(max(age, 0).Seconds())}
	if prev.Status == storage.JobFailed || prev.Status == storage.JobCancelled {
		rerun := false
		res.Status, res.Rerun = string(prev.Status), &rerun
	}
	return res
}

// maybeSweepDedupKeys clears expired keys at most once per sweep
// interval, on the submission path.
func (s *Service) maybeSweepDedupKeys(ctx context.Context, now time.Time) {
	a := s.admit()
	a.mu.Lock()
	due := now.Sub(a.lastSweep) >= dedupSweepEvery
	if due {
		a.lastSweep = now
	}
	a.mu.Unlock()
	if due {
		if _, err := s.SweepDedupKeys(ctx); err != nil {
			slog.Warn("dedup key sweep failed")
			slog.Debug("dedup key sweep failed", "err", err)
		}
	}
}

// SweepDedupKeys clears jobs.dedup_key on every job older than the
// dedup window and reports how many it cleared. The job maintenance loop
// runs it every minute; the submission path runs it too.
func (s *Service) SweepDedupKeys(ctx context.Context) (int64, error) {
	return s.store.Jobs().ClearDedupKeys(ctx, s.admit().clock().Add(-DedupWindow))
}

// RunDedupKeySweep runs SweepDedupKeys every minute until ctx ends, so
// no stored key outlives its window by more than a minute.
func (s *Service) RunDedupKeySweep(ctx context.Context) error {
	t := time.NewTicker(dedupSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if _, err := s.SweepDedupKeys(ctx); err != nil {
				slog.Warn("dedup key sweep failed")
				slog.Debug("dedup key sweep failed", "err", err)
			}
		}
	}
}

// captureDedupKey is a capture body's dedup key; a variable so a test
// counts the computations.
var captureDedupKey = func(w any) string {
	switch w := w.(type) {
	case CapturePageWire:
		return dedupKeyPage(w)
	case *CapturePageWire:
		return dedupKeyPage(*w)
	case CaptureSelectionWire:
		return dedupKeySelection(w)
	case *CaptureSelectionWire:
		return dedupKeySelection(*w)
	case CaptureElementWire:
		return dedupKeyElement(w)
	case *CaptureElementWire:
		return dedupKeyElement(*w)
	case CaptureItemWire:
		return dedupKeyItem(w)
	case *CaptureItemWire:
		return dedupKeyItem(*w)
	}
	return ""
}
