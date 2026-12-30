package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/o-mid/engagepulse/internal/domain"
	"github.com/o-mid/engagepulse/internal/ingest"
	"github.com/o-mid/engagepulse/internal/kafka"
	"github.com/o-mid/engagepulse/internal/metrics"
	"github.com/o-mid/engagepulse/internal/store"
	"github.com/o-mid/engagepulse/internal/tracing"
)

const maxBodyBytes = 1 << 20

type EventAccepter interface {
	EnqueueEvent(ctx context.Context, evt domain.Event) error
}

type DLQLister interface {
	Recent(ctx context.Context, n int) ([]kafka.DeadLetter, error)
}

type Server struct {
	accept EventAccepter
	dlq    DLQLister
	ready  func(context.Context) error
	store  *store.Store
	logger *slog.Logger
	mux    *http.ServeMux
}

func New(st *store.Store, accept EventAccepter, logger *slog.Logger) *Server {
	s := &Server{accept: accept, store: st, logger: logger, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", s.handleLive)
	s.mux.HandleFunc("GET /livez", s.handleLive)
	s.mux.HandleFunc("GET /readyz", s.handleReady)
	s.mux.Handle("GET /metrics", metrics.Handler())
	s.mux.HandleFunc("POST /v1/events", s.handleIngest)
	s.mux.HandleFunc("POST /v1/hmac/rotate", s.requireAPIKey(s.handleRotateHMAC))
	s.mux.HandleFunc("POST /v1/tools/{name}", s.requireAPIKey(s.handleTool))
	s.mux.HandleFunc("GET /v1/players/{id}", s.requireAPIKey(s.handleGetPlayer))
	s.mux.HandleFunc("GET /v1/dlq", s.requireAPIKey(s.handleListDLQ))
	return s
}

func (s *Server) SetDLQ(l DLQLister) {
	s.dlq = l
}

func (s *Server) SetReady(fn func(context.Context) error) {
	s.ready = fn
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) handleLive(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.store != nil {
		if err := s.store.Ping(ctx); err != nil {
			writeReady(w, http.StatusServiceUnavailable, err.Error())
			return
		}
	}
	if s.ready != nil {
		if err := s.ready(ctx); err != nil {
			writeReady(w, http.StatusServiceUnavailable, err.Error())
			return
		}
	}
	writeReady(w, http.StatusOK, "")
}

func writeReady(w http.ResponseWriter, status int, errMsg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]any{"ok": status == http.StatusOK}
	if errMsg != "" {
		body["error"] = errMsg
	}
	_ = json.NewEncoder(w).Encode(body)
}

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(w, r)
	if err != nil {
		writeBodyError(w, err)
		return
	}
	s.acceptSignedEvent(w, r, body, "")
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	return io.ReadAll(r.Body)
}

func writeBodyError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "read body failed")
}

func (s *Server) acceptSignedEvent(w http.ResponseWriter, r *http.Request, body []byte, requireTenantID string) {
	var evt domain.Event
	if err := json.Unmarshal(body, &evt); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := ingest.ValidateEvent(evt); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if requireTenantID != "" && evt.TenantID != requireTenantID {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if evt.OccurredAt.IsZero() {
		evt.OccurredAt = time.Now().UTC()
	}

	tenant, err := s.store.GetTenant(r.Context(), evt.TenantID)
	if err != nil {
		// Same status as bad HMAC — avoid cheap tenant-id probing.
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	sig := r.Header.Get("X-Signature")
	if sig == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// Signature covers timestamp + raw body so a captured request expires.
	keyID := r.Header.Get(ingest.HeaderKeyID)
	timestamp := r.Header.Get(ingest.HeaderTimestamp)
	if err = ingest.VerifyRequestKeys(tenantHMACKeys(tenant, time.Now().UTC()), keyID, timestamp, sig, body, time.Now().UTC()); err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	ctx, span := tracing.Start(r.Context(), "ingest", tracing.EventAttrs(evt.EventID, evt.TenantID)...)
	defer span.End()
	evt.TraceID = tracing.TraceID(ctx)

	// 202 = saved in the outbox. Kafka send happens in the background.
	err = s.accept.EnqueueEvent(ctx, evt)
	if errors.Is(err, store.ErrDuplicateEvent) {
		metrics.EventsIngested.Inc()
		writeAccepted(w, evt)
		return
	}
	if err != nil {
		s.logger.Error("enqueue event", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	metrics.EventsIngested.Inc()
	writeAccepted(w, evt)
}

func (s *Server) handleGetPlayer(w http.ResponseWriter, r *http.Request) {
	tenant, ok := TenantFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	playerID := r.PathValue("id")
	if playerID == "" {
		http.Error(w, "player required", http.StatusBadRequest)
		return
	}
	snap, err := s.store.GetPlayerSnapshot(r.Context(), tenant.ID, playerID)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "player not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.logger.Error("get player", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snap)
}

func writeAccepted(w http.ResponseWriter, evt domain.Event) {
	if evt.TraceID != "" {
		w.Header().Set("X-Trace-Id", evt.TraceID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":   "accepted",
		"event_id": evt.EventID,
	})
}
