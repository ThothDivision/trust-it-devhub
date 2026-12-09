package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/crypto/sha3"
)

//go:embed migrations/*.sql
var migrations embed.FS

type config struct {
	addr, databaseURL, publicBaseURL string
	swaggerURL                       string
	maxConns                         int32
}

type app struct {
	db            *pgxpool.Pool
	publicBaseURL string
	swaggerURL    string
	viewEvents    chan viewEvent
	droppedViews  atomic.Uint64
	metrics       *apiMetrics
}

type requestMetricKey struct {
	method string
	path   string
	status int
}

type apiMetrics struct {
	mu         sync.Mutex
	requests   map[requestMetricKey]uint64
	latency    map[string][6]uint64
	latencySum map[string]float64
	pgErrors   atomic.Uint64
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

type viewEvent struct {
	EventID  string    `json:"event_id"`
	ItemID   string    `json:"item_id"`
	ViewedAt time.Time `json:"viewed_at"`
}

type createItemRequest struct {
	ProducerID  string         `json:"producer_id"`
	SKU         *string        `json:"sku"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Attributes  map[string]any `json:"attributes"`
}

type itemResponse struct {
	ItemID       string         `json:"item_id"`
	PublicURL    string         `json:"public_url"`
	Version      int            `json:"version"`
	CreatedAt    time.Time      `json:"created_at"`
	ProducerID   string         `json:"producer_id"`
	SKU          *string        `json:"sku"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Attributes   map[string]any `json:"attributes"`
	Verification verification   `json:"verification"`
}

type verification struct {
	Result string `json:"result"`
	Reason string `json:"reason"`
}

type apiError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	poolCfg, err := pgxpool.ParseConfig(cfg.databaseURL)
	if err != nil {
		log.Fatalf("parse database URL: %v", err)
	}
	poolCfg.MaxConns = cfg.maxConns
	db, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		log.Fatalf("connect to PostgreSQL: %v", err)
	}
	defer db.Close()
	// Listen first, then connect: a database that is slow to provision must not stop the container from
	// launching (the host marks a deploy failed when the port never opens). /healthz stays 503 until the
	// database answers, and the migrations run as soon as it does.
	go func() {
		for attempt := 1; ; attempt++ {
			err := db.Ping(ctx)
			if err == nil {
				if err = migrate(ctx, db); err == nil {
					log.Printf("PostgreSQL ready, migrations applied (attempt %d)", attempt)
					return
				}
			}
			log.Printf("PostgreSQL not ready (attempt %d): %v", attempt, err)
			wait := time.Duration(attempt) * 2 * time.Second
			if wait > 30*time.Second {
				wait = 30 * time.Second
			}
			time.Sleep(wait)
		}
	}()

	serviceCtx, cancelService := context.WithCancel(ctx)
	defer cancelService()
	service := &app{db: db, publicBaseURL: strings.TrimRight(cfg.publicBaseURL, "/"), swaggerURL: cfg.swaggerURL, viewEvents: make(chan viewEvent, 8192), metrics: &apiMetrics{requests: make(map[requestMetricKey]uint64), latency: make(map[string][6]uint64), latencySum: make(map[string]float64)}}
	service.startViewOutboxWriter(serviceCtx)
	mux := http.NewServeMux()
	if dir := staticDir(); dir != "" {
		mux.HandleFunc("GET /{path...}", service.spaHandler(dir))
	} else {
		mux.HandleFunc("GET /{$}", service.root)
	}
	mux.HandleFunc("POST /api/auth/wallet/challenge", service.walletChallenge)
	mux.HandleFunc("POST /api/auth/wallet/login", service.walletLogin)
	mux.HandleFunc("POST /api/v1/publications", service.requireRole("producer", service.prepareBatchPublication))
	mux.HandleFunc("POST /api/v1/publications/{batchID}/prepare", service.requireRole("producer", service.resumePublication))
	mux.HandleFunc("POST /api/v1/publications/{batchID}/transaction", service.requireRole("producer", service.recordPublicationTransaction))
	mux.HandleFunc("POST /api/v1/items/{itemID}/publication", service.requireRole("producer", service.preparePublication))
	mux.HandleFunc("GET /api/auth/me", service.requireRole("", service.me))
	mux.HandleFunc("POST /api/auth/logout", service.requireRole("", service.logout))
	mux.HandleFunc("GET /api/v1/admin/stats", service.requireRole("admin", service.adminStats))
	mux.HandleFunc("GET /healthz", service.health)
	mux.HandleFunc("GET /metrics", service.metricsHandler)
	mux.HandleFunc("GET /api/v1/items", service.requireRole("", service.listItems))
	mux.HandleFunc("POST /api/v1/items", service.requireRole("producer", service.createItem))
	mux.HandleFunc("GET /api/v1/items/{itemID}", service.getItem)
	mux.HandleFunc("POST /api/v1/items/{itemID}/history", service.requireRole("merchant", service.addHistory))
	mux.HandleFunc("GET /api/v1/items/{itemID}/qr", service.getItemQR)
	mux.HandleFunc("GET /i/{itemID}", service.publicItem)
	mux.HandleFunc("GET /api/v1/items/{itemID}/verification", service.getVerification)
	server := &http.Server{Addr: cfg.addr, Handler: requestID(cors(service.observeRequests(mux))), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("Trust-it API listening on %s", cfg.addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("HTTP server: %v", err)
	}
}

func loadConfig() (config, error) {
	cfg := config{addr: listenAddr(), databaseURL: os.Getenv("DATABASE_URL"), publicBaseURL: env("PUBLIC_BASE_URL", "http://localhost:8080"), swaggerURL: env("SWAGGER_URL", "http://localhost:8082"), maxConns: 20}
	if cfg.databaseURL == "" {
		return cfg, errors.New("DATABASE_URL is required")
	}
	if value := os.Getenv("DATABASE_MAX_CONNS"); value != "" {
		var n int
		if _, err := fmt.Sscanf(value, "%d", &n); err != nil || n < 1 || n > 500 {
			return cfg, errors.New("DATABASE_MAX_CONNS must be between 1 and 500")
		}
		cfg.maxConns = int32(n)
	}
	parsed, err := url.Parse(cfg.publicBaseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return cfg, errors.New("PUBLIC_BASE_URL must be an absolute URL")
	}
	parsed, err = url.Parse(cfg.swaggerURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return cfg, errors.New("SWAGGER_URL must be an absolute URL")
	}
	return cfg, nil
}

// listenAddr is HTTP_ADDR, else ":$PORT" (hosts such as DevHub hand the port in PORT), else ":8080".
func listenAddr() string {
	if v := os.Getenv("HTTP_ADDR"); v != "" {
		return v
	}
	if v := os.Getenv("PORT"); v != "" {
		return ":" + v
	}
	return ":8080"
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func migrate(ctx context.Context, db *pgxpool.Pool) error {
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Conn().Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		var applied bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, entry.Name()).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		sql, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Conn().PgConn().Exec(ctx, string(sql)).ReadAll(); err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ($1)`, entry.Name())
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", entry.Name(), err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", entry.Name(), err)
		}
	}
	return nil
}

func (a *app) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.db.Ping(ctx); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "database unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) observeRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		tracked := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(tracked, r)
		status := tracked.status
		if status == 0 {
			status = http.StatusOK
		}
		path := r.Pattern
		if path == "" {
			path = "unmatched"
		} else if _, pattern, ok := strings.Cut(path, " "); ok {
			path = pattern
		}
		duration := time.Since(started).Seconds()
		key := requestMetricKey{method: r.Method, path: path, status: status}
		labels := r.Method + " " + path
		var buckets [6]uint64
		for i, bound := range [...]float64{0.005, 0.05, 0.1, 0.5, 1, 1e100} {
			if duration <= bound {
				buckets[i] = 1
			}
		}
		a.metrics.mu.Lock()
		a.metrics.requests[key]++
		current := a.metrics.latency[labels]
		for i := range current {
			current[i] += buckets[i]
		}
		a.metrics.latency[labels] = current
		a.metrics.latencySum[labels] += duration
		a.metrics.mu.Unlock()
		if status == http.StatusServiceUnavailable {
			a.metrics.pgErrors.Add(1)
		}
	})
}

func (a *app) metricsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	a.metrics.mu.Lock()
	requestKeys := make([]requestMetricKey, 0, len(a.metrics.requests))
	for key := range a.metrics.requests {
		requestKeys = append(requestKeys, key)
	}
	requestCounts := make(map[requestMetricKey]uint64, len(a.metrics.requests))
	for key, count := range a.metrics.requests {
		requestCounts[key] = count
	}
	latencyKeys := make([]string, 0, len(a.metrics.latency))
	latencyCounts := make(map[string][6]uint64, len(a.metrics.latency))
	latencySums := make(map[string]float64, len(a.metrics.latency))
	for key, count := range a.metrics.latency {
		latencyKeys = append(latencyKeys, key)
		latencyCounts[key] = count
		latencySums[key] = a.metrics.latencySum[key]
	}
	a.metrics.mu.Unlock()
	sort.Slice(requestKeys, func(i, j int) bool {
		left, right := requestKeys[i], requestKeys[j]
		if left.path != right.path {
			return left.path < right.path
		}
		if left.method != right.method {
			return left.method < right.method
		}
		return left.status < right.status
	})
	fmt.Fprintln(w, "# HELP trustit_api_requests_total Total HTTP requests handled by the API.")
	fmt.Fprintln(w, "# TYPE trustit_api_requests_total counter")
	for _, key := range requestKeys {
		fmt.Fprintf(w, "trustit_api_requests_total{method=%q,route=%q,status=%q} %d\n", key.method, key.path, strconv.Itoa(key.status), requestCounts[key])
	}
	fmt.Fprintln(w, "# HELP trustit_api_request_duration_seconds API request duration histogram.")
	fmt.Fprintln(w, "# TYPE trustit_api_request_duration_seconds histogram")
	sort.Strings(latencyKeys)
	for _, key := range latencyKeys {
		method, route, _ := strings.Cut(key, " ")
		labels := fmt.Sprintf("method=%q,route=%q", method, route)
		counts := latencyCounts[key]
		for i, bound := range [...]string{"0.005", "0.05", "0.1", "0.5", "1", "+Inf"} {
			fmt.Fprintf(w, "trustit_api_request_duration_seconds_bucket{%s,le=%q} %d\n", labels, bound, counts[i])
		}
		fmt.Fprintf(w, "trustit_api_request_duration_seconds_count{%s} %d\n", labels, counts[5])
		fmt.Fprintf(w, "trustit_api_request_duration_seconds_sum{%s} %.9f\n", labels, latencySums[key])
	}
	fmt.Fprintln(w, "# HELP trustit_postgres_unavailable_responses_total API responses indicating PostgreSQL or persistence unavailability.")
	fmt.Fprintln(w, "# TYPE trustit_postgres_unavailable_responses_total counter")
	fmt.Fprintf(w, "trustit_postgres_unavailable_responses_total %d\n", a.metrics.pgErrors.Load())
	fmt.Fprintln(w, "# HELP trustit_view_events_dropped_total View events dropped because the in-memory queue was full.")
	fmt.Fprintln(w, "# TYPE trustit_view_events_dropped_total counter")
	fmt.Fprintf(w, "trustit_view_events_dropped_total %d\n", a.droppedViews.Load())

	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	var pending, dead int64
	var oldestAge float64
	err := a.db.QueryRow(ctx, `SELECT
		COUNT(*) FILTER (WHERE d.status IN ('pending','processing')),
		COUNT(*) FILTER (WHERE d.status='dead'),
		COALESCE(EXTRACT(EPOCH FROM now() - MIN(e.created_at) FILTER (WHERE d.status IN ('pending','processing'))),0)
		FROM outbox_deliveries d JOIN outbox_events e USING (outbox_id)`).Scan(&pending, &dead, &oldestAge)
	pgUp := 1
	if err != nil {
		pgUp = 0
		pending, dead, oldestAge = 0, 0, 0
	}
	fmt.Fprintln(w, "# HELP trustit_postgres_up Whether PostgreSQL is reachable and queue metrics can be collected.")
	fmt.Fprintln(w, "# TYPE trustit_postgres_up gauge")
	fmt.Fprintf(w, "trustit_postgres_up %d\n", pgUp)
	fmt.Fprintln(w, "# HELP trustit_outbox_pending_deliveries Number of pending or leased outbox deliveries.")
	fmt.Fprintln(w, "# TYPE trustit_outbox_pending_deliveries gauge")
	fmt.Fprintf(w, "trustit_outbox_pending_deliveries %d\n", pending)
	fmt.Fprintln(w, "# HELP trustit_outbox_dead_deliveries Number of dead-lettered outbox deliveries.")
	fmt.Fprintln(w, "# TYPE trustit_outbox_dead_deliveries gauge")
	fmt.Fprintf(w, "trustit_outbox_dead_deliveries %d\n", dead)
	fmt.Fprintln(w, "# HELP trustit_outbox_oldest_pending_seconds Age of the oldest pending or leased outbox delivery.")
	fmt.Fprintln(w, "# TYPE trustit_outbox_oldest_pending_seconds gauge")
	fmt.Fprintf(w, "trustit_outbox_oldest_pending_seconds %.3f\n", oldestAge)
}

func (a *app) root(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, a.swaggerURL, http.StatusFound)
}

func (a *app) createItem(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, r, http.StatusBadRequest, "invalid_content_type", "Content-Type must be application/json")
		return
	}
	var req createItemRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", "request body is not valid JSON")
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, r, http.StatusBadRequest, "invalid_json", "request body must contain one JSON object")
		return
	}
	if u, ok := r.Context().Value(userContextKey{}).(user); ok {
		req.ProducerID = u.ID
	}
	if err := validateCreateRequest(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_item", err.Error())
		return
	}
	if req.Attributes == nil {
		req.Attributes = map[string]any{}
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" || len(key) > 200 {
		writeError(w, r, http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key is required and must be at most 200 characters")
		return
	}
	requestBytes, _ := json.Marshal(req)
	requestHash := sha256.Sum256(requestBytes)

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not start database transaction")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not reserve idempotency key")
		return
	}
	var oldHash []byte
	var oldResponse []byte
	err = tx.QueryRow(ctx, `SELECT request_hash, response_body FROM idempotency_keys WHERE idempotency_key=$1`, key).Scan(&oldHash, &oldResponse)
	if err == nil {
		if !equalBytes(oldHash, requestHash[:]) {
			writeError(w, r, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different request body")
			return
		}
		if err = tx.Commit(ctx); err != nil {
			writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not complete request")
			return
		}
		writeJSON(w, http.StatusCreated, oldResponse)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not read idempotency record")
		return
	}

	itemID, err := newUUID()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "could not create item ID")
		return
	}
	now := time.Now().UTC()
	canonical := struct {
		ItemID                  string         `json:"item_id"`
		ProducerID              string         `json:"producer_id"`
		SKU                     *string        `json:"sku"`
		Name                    string         `json:"name"`
		Description             string         `json:"description"`
		Attributes              map[string]any `json:"attributes"`
		SchemaVersion           int            `json:"schema_version"`
		CanonicalizationVersion int            `json:"canonicalization_version"`
		Version                 int            `json:"version"`
	}{itemID, req.ProducerID, req.SKU, req.Name, req.Description, req.Attributes, 1, 1, 1}
	canonicalBytes, err := json.Marshal(canonical)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "could not serialize item")
		return
	}
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte{0x00})
	h.Write(canonicalBytes)
	canonicalHash := h.Sum(nil)
	attrs, _ := json.Marshal(req.Attributes)

	_, err = tx.Exec(ctx, `INSERT INTO items(item_id,current_version,created_at) VALUES ($1,1,$2)`, itemID, now)
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO item_versions(item_id,version,producer_id,sku,name,description,attributes,schema_version,canonicalization_version,canonical_bytes,canonical_hash,created_at,blockchain_status) VALUES ($1,1,$2,$3,$4,$5,$6,1,1,$7,$8,$9,'pending')`, itemID, req.ProducerID, req.SKU, req.Name, req.Description, attrs, canonicalBytes, canonicalHash, now)
	}
	response := itemResponse{ItemID: itemID, PublicURL: a.publicBaseURL + "/i/" + itemID, Version: 1, CreatedAt: now, ProducerID: req.ProducerID, SKU: req.SKU, Name: req.Name, Description: req.Description, Attributes: req.Attributes, Verification: verification{Result: "unconfirmed", Reason: "awaiting_batch"}}
	responseBytes, _ := json.Marshal(response)
	if err == nil {
		var eventID string
		eventID, err = newUUID()
		if err == nil {
			payload, _ := json.Marshal(map[string]any{"item_id": itemID, "version": 1})
			var outboxID int64
			err = tx.QueryRow(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES ($1,'item_version',$2,'item_version.created',$3) RETURNING outbox_id`, eventID, itemID, payload).Scan(&outboxID)
			if err == nil {
				_, err = tx.Exec(ctx, `INSERT INTO outbox_deliveries(outbox_id,consumer_name) VALUES ($1,'blockchain_batcher')`, outboxID)
			}
		}
	}
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO idempotency_keys(idempotency_key,request_hash,response_body) VALUES ($1,$2,$3)`, key, requestHash[:], responseBytes)
	}
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not save item")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not save item")
		return
	}
	writeJSON(w, http.StatusCreated, responseBytes)
}

func (a *app) getItem(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("itemID")
	if !isUUID(itemID) {
		writeError(w, r, http.StatusBadRequest, "invalid_item_id", "item_id must be a UUID")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var response itemResponse
	var attributes []byte
	var status, batchID string
	err := a.db.QueryRow(ctx, `SELECT v.item_id::text,v.version,v.created_at,v.producer_id,v.sku,v.name,v.description,v.attributes,v.blockchain_status,COALESCE(v.blockchain_batch_id::text,'') FROM items i JOIN item_versions v ON v.item_id=i.item_id AND v.version=i.current_version WHERE i.item_id=$1`, itemID).
		Scan(&response.ItemID, &response.Version, &response.CreatedAt, &response.ProducerID, &response.SKU, &response.Name, &response.Description, &attributes, &status, &batchID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, http.StatusNotFound, "not_found", "item not found")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not load item")
		return
	}
	if err := json.Unmarshal(attributes, &response.Attributes); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not decode item")
		return
	}
	var history []map[string]any = []map[string]any{}
	rows, err := a.db.Query(ctx, `SELECT event_id::text,event_type,occurred_at,recorded_at,actor_id,payload FROM item_history_events WHERE item_id=$1 ORDER BY occurred_at,event_id`, itemID)
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not load item history")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var event map[string]any
		var eventID, eventType string
		var occurredAt, recordedAt time.Time
		var actor *string
		var payload []byte
		if err := rows.Scan(&eventID, &eventType, &occurredAt, &recordedAt, &actor, &payload); err != nil {
			writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not load item history")
			return
		}
		var decoded any
		_ = json.Unmarshal(payload, &decoded)
		event = map[string]any{"event_id": eventID, "event_type": eventType, "occurred_at": occurredAt, "recorded_at": recordedAt, "actor_id": actor, "payload": decoded}
		history = append(history, event)
	}
	if rows.Err() != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not load item history")
		return
	}
	response.PublicURL = a.publicBaseURL + "/i/" + itemID
	response.Verification = verification{Result: "unconfirmed", Reason: "awaiting_batch"}
	_ = status
	data := a.verificationData(ctx, itemID)
	response.Verification = verification{Result: data["result"].(string), Reason: data["reason"].(string)}
	a.recordView(itemID)
	writeJSONValue(w, http.StatusOK, map[string]any{"item": response, "history": history})
}

type createHistoryRequest struct {
	EventID    string         `json:"event_id"`
	EventType  string         `json:"event_type"`
	OccurredAt time.Time      `json:"occurred_at"`
	ActorID    *string        `json:"actor_id"`
	Payload    map[string]any `json:"payload"`
}

type historyResponse struct {
	EventID    string    `json:"event_id"`
	RecordedAt time.Time `json:"recorded_at"`
}

func (a *app) addHistory(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("itemID")
	if !isUUID(itemID) {
		writeError(w, r, http.StatusBadRequest, "invalid_item_id", "item_id must be a UUID")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, r, http.StatusBadRequest, "invalid_content_type", "Content-Type must be application/json")
		return
	}
	var req createHistoryRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_json", "request body is not valid JSON")
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, r, http.StatusBadRequest, "invalid_json", "request body must contain one JSON object")
		return
	}
	req.EventType = strings.TrimSpace(req.EventType)
	if req.EventType == "" || len(req.EventType) > 100 || req.OccurredAt.IsZero() {
		writeError(w, r, http.StatusBadRequest, "invalid_history_event", "event_type and occurred_at are required")
		return
	}
	if req.ActorID != nil {
		actor := strings.TrimSpace(*req.ActorID)
		if actor == "" || len(actor) > 200 {
			writeError(w, r, http.StatusBadRequest, "invalid_history_event", "actor_id must be non-empty and at most 200 characters when provided")
			return
		}
		req.ActorID = &actor
	}
	if req.Payload == nil {
		req.Payload = map[string]any{}
	}
	if req.EventID != "" && !isUUID(req.EventID) {
		writeError(w, r, http.StatusBadRequest, "invalid_event_id", "event_id must be a UUID")
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		idempotencyKey = req.EventID
	}
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		writeError(w, r, http.StatusBadRequest, "invalid_idempotency_key", "provide Idempotency-Key or event_id")
		return
	}
	requestBytes, err := json.Marshal(req)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_history_event", "could not serialize request")
		return
	}
	requestHash := sha256.Sum256(requestBytes)
	key := "history:" + itemID + ":" + idempotencyKey
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not start database transaction")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not reserve idempotency key")
		return
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM items WHERE item_id=$1)`, itemID).Scan(&exists); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not check item")
		return
	}
	if !exists {
		writeError(w, r, http.StatusNotFound, "not_found", "item not found")
		return
	}
	var oldHash, oldResponse []byte
	err = tx.QueryRow(ctx, `SELECT request_hash,response_body FROM idempotency_keys WHERE idempotency_key=$1`, key).Scan(&oldHash, &oldResponse)
	if err == nil {
		if !equalBytes(oldHash, requestHash[:]) {
			writeError(w, r, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different request body")
			return
		}
		if err = tx.Commit(ctx); err != nil {
			writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not complete request")
			return
		}
		writeJSON(w, http.StatusCreated, oldResponse)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not read idempotency record")
		return
	}
	eventID := req.EventID
	if eventID == "" {
		eventID, err = newUUID()
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "could not create event ID")
			return
		}
	}
	var eventExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM item_history_events WHERE event_id=$1)`, eventID).Scan(&eventExists); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not check event ID")
		return
	}
	if eventExists {
		writeError(w, r, http.StatusConflict, "event_id_conflict", "event_id is already in use")
		return
	}
	recordedAt := time.Now().UTC()
	payloadBytes, _ := json.Marshal(req.Payload)
	_, err = tx.Exec(ctx, `INSERT INTO item_history_events(event_id,item_id,event_type,occurred_at,recorded_at,actor_id,payload) VALUES ($1,$2,$3,$4,$5,$6,$7)`, eventID, itemID, req.EventType, req.OccurredAt.UTC(), recordedAt, req.ActorID, payloadBytes)
	responseBytes, _ := json.Marshal(historyResponse{EventID: eventID, RecordedAt: recordedAt})
	if err == nil {
		outboxID, outboxErr := newUUID()
		if outboxErr != nil {
			err = outboxErr
		} else {
			outboxPayload, _ := json.Marshal(map[string]any{"event_id": eventID, "item_id": itemID, "event_type": req.EventType, "occurred_at": req.OccurredAt.UTC(), "actor_id": req.ActorID, "payload": req.Payload})
			_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES ($1,'item',$2,'history_event.created',$3)`, outboxID, itemID, outboxPayload)
		}
	}
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO idempotency_keys(idempotency_key,request_hash,response_body) VALUES ($1,$2,$3)`, key, requestHash[:], responseBytes)
	}
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not save history event")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not save history event")
		return
	}
	writeJSON(w, http.StatusCreated, responseBytes)
}

func (a *app) recordView(itemID string) {
	eventID, err := newUUID()
	if err != nil {
		return
	}
	view := viewEvent{EventID: eventID, ItemID: itemID, ViewedAt: time.Now().UTC()}
	select {
	case a.viewEvents <- view:
	default:
		dropped := a.droppedViews.Add(1)
		if dropped%100 == 1 {
			log.Printf("analytics view buffer full; dropped %d view events", dropped)
		}
	}
}

func (a *app) startViewOutboxWriter(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case view := <-a.viewEvents:
				backoff := time.Second
				for {
					writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					err := a.saveViewOutbox(writeCtx, view)
					cancel()
					if err == nil {
						break
					}
					log.Printf("persist view event %s: %v", view.EventID, err)
					timer := time.NewTimer(backoff)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
					if backoff < 30*time.Second {
						backoff *= 2
					}
				}
			}
		}
	}()
}

func (a *app) saveViewOutbox(ctx context.Context, view viewEvent) error {
	payload, err := json.Marshal(view)
	if err != nil {
		return err
	}
	tx, err := a.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var outboxID int64
	if err := tx.QueryRow(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES ($1,'item',$2,'view.recorded',$3) RETURNING outbox_id`, view.EventID, view.ItemID, payload).Scan(&outboxID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outbox_deliveries(outbox_id,consumer_name) VALUES ($1,'clickhouse')`, outboxID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *app) getItemQR(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("itemID")
	if !isUUID(itemID) {
		writeError(w, r, http.StatusBadRequest, "invalid_item_id", "item_id must be a UUID")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var exists bool
	if err := a.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM items WHERE item_id=$1)`, itemID).Scan(&exists); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "could not check item")
		return
	}
	if !exists {
		writeError(w, r, http.StatusNotFound, "not_found", "item not found")
		return
	}
	image, err := qrcode.Encode(a.publicBaseURL+"/i/"+itemID, qrcode.Medium, 256)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "qr_generation_failed", "could not generate QR code")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", `inline; filename="`+itemID+`.png"`)
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(image)
}

func validateCreateRequest(req *createItemRequest) error {
	req.ProducerID = strings.TrimSpace(req.ProducerID)
	req.Name = strings.TrimSpace(req.Name)
	if req.ProducerID == "" || len(req.ProducerID) > 200 {
		return errors.New("producer_id is required and must be at most 200 characters")
	}
	if req.Name == "" || len(req.Name) > 500 {
		return errors.New("name is required and must be at most 500 characters")
	}
	if len(req.Description) > 10000 {
		return errors.New("description must be at most 10000 characters")
	}
	if req.SKU != nil {
		value := strings.TrimSpace(*req.SKU)
		if value == "" || len(value) > 200 {
			return errors.New("sku must be non-empty and at most 200 characters when provided")
		}
		req.SKU = &value
	}
	return nil
}

func newUUID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	b := make([]byte, 36)
	hex.Encode(b[0:8], id[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], id[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], id[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], id[8:10])
	b[23] = '-'
	hex.Encode(b[24:36], id[10:16])
	return string(b), nil
}

func isUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	_, err := hex.DecodeString(compact)
	return err == nil
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeJSONValue(w, status, apiError{Code: code, Message: message, RequestID: r.Header.Get("X-Request-ID")})
}

func writeJSONValue(w http.ResponseWriter, status int, value any) {
	data, _ := json.Marshal(value)
	writeJSON(w, status, data)
}

func writeJSON(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := newUUID()
		if err != nil {
			id = "unavailable"
		}
		w.Header().Set("X-Request-ID", id)
		r.Header.Set("X-Request-ID", id)
		next.ServeHTTP(w, r)
	})
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Origin")
		if r.Header.Get("Origin") == frontendURL() {
			w.Header().Set("Access-Control-Allow-Origin", frontendURL())
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Idempotency-Key")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
