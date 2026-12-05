package http

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
)

func readReq(p *authn.Principal) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	if p != nil {
		r = r.WithContext(authn.WithPrincipal(r.Context(), p))
	}
	return r
}

func TestReadLimiterThrottlesPerPrincipalNotOwner(t *testing.T) {
	now := time.Now()
	l := NewReadLimiter(2, 0, func() time.Time { return now })
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := l.Middleware(false)(ok)

	reader := &authn.Principal{ID: "prn_a", Kind: "person"}
	other := &authn.Principal{ID: "prn_b", Kind: "person"}
	owner := &authn.Principal{ID: "owner", Kind: "owner"}
	do := func(p *authn.Principal) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, readReq(p))
		return rec.Code
	}
	assert.Equal(t, 200, do(reader))
	assert.Equal(t, 200, do(reader))
	assert.Equal(t, http.StatusTooManyRequests, do(reader))
	assert.Equal(t, 200, do(other), "another principal has its own budget")
	for range 10 {
		require.Equal(t, 200, do(owner), "owner is exempt")
	}
	now = now.Add(time.Minute)
	assert.Equal(t, 200, do(reader), "the budget refills")

	rec := httptest.NewRecorder()
	do(reader)
	do(reader)
	h.ServeHTTP(rec, readReq(reader))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.NotEmpty(t, rec.Header().Get("Retry-After"))
	assert.Contains(t, rec.Body.String(), CodeRateLimited)
}

func TestReadLimiterCapsConcurrentStreams(t *testing.T) {
	l := NewReadLimiter(0, 2, nil)
	release := make(chan struct{})
	var wg sync.WaitGroup
	started := make(chan struct{}, 4)
	h := l.Middleware(true)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
	}))
	p := &authn.Principal{ID: "prn_a", Kind: "person"}
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); h.ServeHTTP(httptest.NewRecorder(), readReq(p)) }()
	}
	<-started
	<-started
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, readReq(p))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	close(release)
	wg.Wait()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, readReq(p))
	assert.Equal(t, 200, rec.Code, "a closed stream frees its slot")
}
