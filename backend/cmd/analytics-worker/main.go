package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	consumerName = "clickhouse"
	batchSize    = 20
	maxAttempts  = 10
)

type config struct {
	databaseURL        string
	clickhouseURL      string
	clickhouseDB       string
	clickhouseUser     string
	clickhousePassword string
}

type delivery struct {
	outboxID  int64
	attempts  int
	eventID   string
	eventType string
	payload   []byte
}

type viewEvent struct {
	EventID  string    `json:"event_id"`
	ItemID   string    `json:"item_id"`
	ViewedAt time.Time `json:"viewed_at"`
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
	poolCfg.MaxConns = 10
	db, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		log.Fatalf("connect to PostgreSQL: %v", err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		log.Fatalf("ping PostgreSQL: %v", err)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	for {
		if err := ensureClickHouse(ctx, client, cfg); err == nil {
			break
		} else {
			log.Printf("waiting for ClickHouse: %v", err)
			time.Sleep(2 * time.Second)
		}
	}
	log.Printf("ClickHouse analytics worker started for database %q", cfg.clickhouseDB)
	for {
		batch, err := claimBatch(ctx, db)
		if err != nil {
			log.Printf("claim ClickHouse deliveries: %v", err)
			pause(ctx, time.Second)
			continue
		}
		if len(batch) == 0 {
			pause(ctx, 500*time.Millisecond)
			continue
		}
		for _, item := range batch {
			if err := deliver(ctx, db, client, cfg, item); err != nil {
				log.Printf("deliver outbox event %d to ClickHouse (attempt %d): %v", item.outboxID, item.attempts, err)
				if markErr := failDelivery(ctx, db, item, err); markErr != nil {
					log.Printf("record ClickHouse delivery failure %d: %v", item.outboxID, markErr)
				}
				continue
			}
			if err := ackDelivery(ctx, db, item.outboxID); err != nil {
				log.Printf("ack ClickHouse delivery %d: %v", item.outboxID, err)
			}
		}
	}
}

func loadConfig() (config, error) {
	cfg := config{
		databaseURL:        os.Getenv("DATABASE_URL"),
		clickhouseURL:      strings.TrimRight(env("CLICKHOUSE_HTTP_URL", "http://clickhouse:8123"), "/"),
		clickhouseDB:       env("CLICKHOUSE_DB", "trustit"),
		clickhouseUser:     env("CLICKHOUSE_USER", "trustit"),
		clickhousePassword: os.Getenv("CLICKHOUSE_PASSWORD"),
	}
	if cfg.databaseURL == "" {
		return cfg, errors.New("DATABASE_URL is required")
	}
	parsed, err := url.Parse(cfg.clickhouseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return cfg, errors.New("CLICKHOUSE_HTTP_URL must be an absolute HTTP(S) URL")
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9_]+$`).MatchString(cfg.clickhouseDB) {
		return cfg, errors.New("CLICKHOUSE_DB may contain only letters, numbers, and underscores")
	}
	if cfg.clickhousePassword == "" {
		return cfg, errors.New("CLICKHOUSE_PASSWORD is required")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func ensureClickHouse(ctx context.Context, client *http.Client, cfg config) error {
	query := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s.views (event_id UUID, item_id UUID, viewed_at DateTime64(3, 'UTC')) ENGINE = ReplacingMergeTree ORDER BY event_id", cfg.clickhouseDB)
	return postQuery(ctx, client, cfg, query, nil)
}

func claimBatch(ctx context.Context, db *pgxpool.Pool) ([]delivery, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE outbox_deliveries SET status='dead', locked_until=NULL, last_error=COALESCE(last_error,'maximum delivery attempts exceeded') WHERE consumer_name=$1 AND attempts >= $2 AND ((status='pending' AND next_attempt_at <= now()) OR (status='processing' AND locked_until <= now()))`, consumerName, maxAttempts); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `WITH candidates AS (
		SELECT d.outbox_id
		FROM outbox_deliveries d
		JOIN outbox_events e ON e.outbox_id=d.outbox_id
		WHERE d.consumer_name=$1 AND e.event_type='view.recorded'
		  AND d.attempts < $3
		  AND ((d.status='pending' AND d.next_attempt_at <= now()) OR (d.status='processing' AND d.locked_until <= now()))
		ORDER BY d.outbox_id
		LIMIT $2
		FOR UPDATE OF d SKIP LOCKED
	)
	UPDATE outbox_deliveries d
	SET status='processing', attempts=d.attempts+1, locked_until=now()+interval '5 minutes', last_error=NULL
	FROM candidates c JOIN outbox_events e ON e.outbox_id=c.outbox_id
	WHERE d.outbox_id=c.outbox_id AND d.consumer_name=$1
	RETURNING d.outbox_id,d.attempts,e.event_id::text,e.event_type,e.payload`, consumerName, batchSize, maxAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []delivery
	for rows.Next() {
		var item delivery
		if err := rows.Scan(&item.outboxID, &item.attempts, &item.eventID, &item.eventType, &item.payload); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return items, nil
}

func deliver(ctx context.Context, db *pgxpool.Pool, client *http.Client, cfg config, item delivery) error {
	if item.eventType != "view.recorded" {
		return fmt.Errorf("unsupported ClickHouse event type %q", item.eventType)
	}
	var event viewEvent
	if err := json.Unmarshal(item.payload, &event); err != nil {
		return fmt.Errorf("decode view payload: %w", err)
	}
	if event.EventID == "" {
		event.EventID = item.eventID
	}
	row, err := json.Marshal(event)
	if err != nil {
		return err
	}
	query := fmt.Sprintf("INSERT INTO %s.views FORMAT JSONEachRow", cfg.clickhouseDB)
	if err := postQuery(ctx, client, cfg, query, append(row, '\n')); err != nil {
		return err
	}
	return nil
}

func postQuery(ctx context.Context, client *http.Client, cfg config, query string, body []byte) error {
	u, err := url.Parse(cfg.clickhouseURL)
	if err != nil {
		return err
	}
	values := u.Query()
	values.Set("query", query)
	u.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.SetBasicAuth(cfg.clickhouseUser, cfg.clickhousePassword)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		text := string(body)
		if len(text) > 1000 {
			text = text[:1000]
		}
		return fmt.Errorf("ClickHouse returned %s: %s", resp.Status, text)
	}
	return nil
}

func ackDelivery(ctx context.Context, db *pgxpool.Pool, outboxID int64) error {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE outbox_deliveries SET status='delivered', delivered_at=now(), locked_until=NULL, last_error=NULL WHERE outbox_id=$1 AND consumer_name=$2`, outboxID, consumerName); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE outbox_events e SET published_at=now() WHERE e.outbox_id=$1 AND NOT EXISTS (SELECT 1 FROM outbox_deliveries d WHERE d.outbox_id=e.outbox_id AND d.status <> 'delivered')`, outboxID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func failDelivery(ctx context.Context, db *pgxpool.Pool, item delivery, cause error) error {
	status := "pending"
	backoff := time.Duration(1<<min(item.attempts, 8)) * time.Second
	if item.attempts >= maxAttempts {
		status = "dead"
		backoff = 0
	}
	message := cause.Error()
	if len(message) > 1000 {
		message = message[:1000]
	}
	_, err := db.Exec(ctx, `UPDATE outbox_deliveries SET status=$3, next_attempt_at=now()+$4::interval, locked_until=NULL, last_error=$5 WHERE outbox_id=$1 AND consumer_name=$2`, item.outboxID, consumerName, status, backoff.String(), message)
	return err
}

func pause(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
