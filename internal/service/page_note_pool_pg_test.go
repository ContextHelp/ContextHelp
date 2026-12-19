//go:build integration

package service

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
)

// The page lock holds one connection; every read under it runs on the
// lock's transaction, never a second connection, so a small pool and
// concurrent callers of one page finish, in bounded time, with no
// deadlock: set note writes on a plain and a sealed page, the owner's
// reads (which seal a plain note found beside an encrypted capture) and
// erasures.
func TestPageNoteLockSmallPool_Postgres(t *testing.T) {
	for _, pool := range []int{1, 2} {
		t.Run(fmt.Sprintf("pool %d", pool), func(t *testing.T) {
			drv := freshPostgres(t)
			kp := memKeys(t)
			svc := noteSvc(drv, kp)
			const plain, sealed = "https://example.com/pool-plain", "https://example.com/pool-sealed"
			storeHighlight(t, drv, nil, plain, "pp-1")
			storeHighlight(t, drv, kp, sealed, "ps-1")
			for i := 0; i < 6; i++ {
				storeHighlight(t, drv, nil, plain, fmt.Sprintf("pp-x%d", i))
			}
			_, err := svc.SetPageNote(ownerCtx(), sealed, "warm", 0)
			require.NoError(t, err)
			drv.(*postgres.Driver).DB().SetMaxOpenConns(pool)

			ctx, cancel := context.WithTimeout(ownerCtx(), 30*time.Second)
			defer cancel()
			const callers = 8
			errs := make(chan error, 3*callers)
			var wg sync.WaitGroup
			start := time.Now()
			for i := 0; i < callers; i++ {
				wg.Add(3)
				go func(i int) {
					defer wg.Done()
					_, err := svc.SetPageNote(ctx, plain, fmt.Sprintf("plain %d", i), 0)
					errs <- err
				}(i)
				go func(i int) {
					defer wg.Done()
					_, err := svc.SetPageNote(ctx, sealed, fmt.Sprintf("sealed %d", i), 0)
					errs <- err
				}(i)
				go func(i int) {
					defer wg.Done()
					_, err := svc.PageHighlights(ctx, sealed, "")
					if err == nil {
						_, err = svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: plain + storage.SelectionKeyMark + fmt.Sprintf("pp-x%d", i%6)})
					}
					errs <- err
				}(i)
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			require.Less(t, time.Since(start), 30*time.Second)
		})
	}
}
