package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/o-mid/engagepulse/internal/api/httpapi"
	"github.com/o-mid/engagepulse/internal/domain"
	"github.com/o-mid/engagepulse/internal/ingest"
	"github.com/o-mid/engagepulse/internal/store"
)

func TestIngestRejectsBadHMAC(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	body := depositBody(t, "acme-casino", "sec-player-hmac", "sec-evt-hmac")
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/events", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	ingest.ApplySignature(req.Header, "wrong-secret", "", body, time.Now())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", resp.StatusCode)
	}
}

func TestIngestRejectsUnknownTenant(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	body := depositBody(t, "no-such-tenant", "sec-player-tenant", "sec-evt-tenant")
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/events", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	ingest.ApplySignature(req.Header, "hmac_acme_dev_secret", "", body, time.Now())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d want 401 body=%s", resp.StatusCode, b)
	}
}

func TestIngestRejectsStaleTimestamp(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	body := depositBody(t, "acme-casino", "sec-player-stale-"+suffix, "sec-evt-stale-"+suffix)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/events", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	ingest.ApplySignature(req.Header, "hmac_acme_dev_secret", "", body, time.Now().Add(-10*time.Minute))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d want 401 body=%s", resp.StatusCode, b)
	}
}

func TestIngestRejectsBodyOnlySignature(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	body := depositBody(t, "acme-casino", "sec-player-replay-"+suffix, "sec-evt-replay-"+suffix)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/events", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Signature", ingest.Sign("hmac_acme_dev_secret", body))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d want 401 body=%s", resp.StatusCode, b)
	}
}

func TestIngestRejectsOverlongEventID(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	body := depositBody(t, "acme-casino", "sec-player-long", strings.Repeat("e", ingest.MaxIDLength+1))
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/events", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	ingest.ApplySignature(req.Header, "hmac_acme_dev_secret", "", body, time.Now())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d want 400 body=%s", resp.StatusCode, b)
	}
}

func TestRotateRejectsOversizedBody(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	payload := []byte(`{"secret":"hmac_acme_rotated","overlap_seconds":1,"pad":"` + strings.Repeat("a", 1<<20) + `"}`)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/hmac/rotate", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "ak_acme_dev_001")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d want 413 body=%s", resp.StatusCode, b)
	}
}

func TestGetPlayerHidesCrossTenant(t *testing.T) {
	st, srv := newSecurityTestServer(t)
	defer st.Close()
	defer srv.Close()

	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	playerID := "sec-cross-" + suffix
	if err := st.EnsurePlayer(ctx, "acme-casino", playerID); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/v1/players/"+playerID, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("X-API-Key", "ak_nova_dev_001")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status=%d want 404 body=%s", resp.StatusCode, b)
	}
	if json.Valid(b) {
		t.Fatalf("cross-tenant body is JSON: %s", b)
	}
	if bytes.Contains(b, []byte("vip")) || bytes.Contains(b, []byte("balance")) || bytes.Contains(b, []byte("acme-casino")) {
		t.Fatalf("cross-tenant body leaked snapshot: %s", b)
	}
}

func newSecurityTestServer(t *testing.T) (*store.Store, *httptest.Server) {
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
	api := httpapi.New(st, st, slog.Default())
	return st, httptest.NewServer(api.Handler())
}

func depositBody(t *testing.T, tenantID, playerID, eventID string) []byte {
	t.Helper()
	evt := domain.Event{
		EventID:    eventID,
		TenantID:   tenantID,
		PlayerID:   playerID,
		Type:       domain.EventDeposit,
		Amount:     25,
		OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(evt)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return body
}
