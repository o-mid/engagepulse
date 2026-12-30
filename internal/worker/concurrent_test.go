package worker_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/o-mid/engagepulse/internal/domain"
	"github.com/o-mid/engagepulse/internal/store"
	"github.com/o-mid/engagepulse/internal/worker"
)

func TestConcurrentDepositsCreditWelcomeOnce(t *testing.T) {
	st := openConcurrentStore(t)
	defer st.Close()

	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tenantID := "acme-casino"
	playerID := "conc-welcome-" + suffix
	if err := st.EnsurePlayer(ctx, tenantID, playerID); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	w := worker.New(st, slog.Default())
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- w.Handle(ctx, domain.Event{
				EventID:    fmt.Sprintf("conc-dep-%s-%d", suffix, i),
				TenantID:   tenantID,
				PlayerID:   playerID,
				Type:       domain.EventDeposit,
				Amount:     25,
				OccurredAt: time.Now().UTC(),
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("handle: %v", err)
		}
	}

	snap, err := st.GetPlayerSnapshot(ctx, tenantID, playerID)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Balance != 100 {
		t.Fatalf("balance=%d want 100", snap.Balance)
	}
}

func TestConcurrentBetsKeepFullScore(t *testing.T) {
	st := openConcurrentStore(t)
	defer st.Close()

	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tenantID := "acme-casino"
	playerID := "conc-bets-" + suffix
	if err := st.EnsurePlayer(ctx, tenantID, playerID); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	w := worker.New(st, slog.Default())
	const n = 8
	const amount int64 = 100
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- w.Handle(ctx, domain.Event{
				EventID:    fmt.Sprintf("conc-bet-%s-%d", suffix, i),
				TenantID:   tenantID,
				PlayerID:   playerID,
				Type:       domain.EventBetPlaced,
				Amount:     amount,
				OccurredAt: time.Now().UTC(),
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("handle: %v", err)
		}
	}

	snap, err := st.GetPlayerSnapshot(ctx, tenantID, playerID)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	want := int64(n) * amount
	if snap.Score != want {
		t.Fatalf("score=%d want %d", snap.Score, want)
	}
	if snap.IntegrityFlag != domain.FlagVelocity {
		t.Fatalf("integrity_flag=%q want %q", snap.IntegrityFlag, domain.FlagVelocity)
	}
}

func openConcurrentStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err = st.Migrate(ctx); err != nil {
		st.Close()
		t.Fatalf("migrate: %v", err)
	}
	return st
}
