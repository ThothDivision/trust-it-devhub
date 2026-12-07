package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type itemListCursor struct {
	CreatedAt time.Time `json:"created_at"`
	ItemID    string    `json:"item_id"`
}
type itemListEntry struct {
	ItemID            string    `json:"item_id"`
	ProducerID        string    `json:"producer_id"`
	SKU               *string   `json:"sku"`
	Name              string    `json:"name"`
	CreatedAt         time.Time `json:"created_at"`
	PublicationStatus string    `json:"publication_status"`
	BatchID           string    `json:"batch_id"`
	BatchCount        int       `json:"batch_count"`
}

func listOptions(values url.Values) (string, int, *itemListCursor, error) {
	query := strings.TrimSpace(values.Get("q"))
	if len(query) > 500 {
		return "", 0, nil, errors.New("Search must be at most 500 bytes")
	}
	limit := 50
	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			return "", 0, nil, errors.New("Limit must be between 1 and 100")
		}
		limit = n
	}
	var cursor *itemListCursor
	if raw := values.Get("cursor"); raw != "" {
		if len(raw) > 500 {
			return "", 0, nil, errors.New("Invalid pagination cursor")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		var c itemListCursor
		if err != nil || json.Unmarshal(decoded, &c) != nil || c.CreatedAt.IsZero() || !isUUID(c.ItemID) {
			return "", 0, nil, errors.New("Invalid pagination cursor")
		}
		cursor = &c
	}
	return query, limit, cursor, nil
}
func encodeListCursor(item itemListEntry) string {
	b, _ := json.Marshal(itemListCursor{CreatedAt: item.CreatedAt, ItemID: item.ItemID})
	return base64.RawURLEncoding.EncodeToString(b)
}
func (a *app) listItems(w http.ResponseWriter, r *http.Request) {
	query, limit, cursor, err := listOptions(r.URL.Query())
	if err != nil {
		writeError(w, r, 400, "invalid_query", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var before any
	beforeID := "00000000-0000-4000-8000-000000000000"
	if cursor != nil {
		before = cursor.CreatedAt
		beforeID = cursor.ItemID
	}
	status := r.URL.Query().Get("publication_status")
	if status != "" && status != "awaiting" && status != "confirming" && status != "published" {
		writeError(w, r, 400, "invalid_query", "Invalid publication status")
		return
	}
	owner := ""
	if r.URL.Query().Get("mine") == "true" {
		owner = r.Context().Value(userContextKey{}).(user).ID
	}
	rows, err := a.db.Query(ctx, `WITH products AS (
 SELECT i.item_id,v.producer_id,v.sku,v.name,i.created_at,COALESCE(b.batch_id::text,'') AS batch_id,COALESCE(b.item_count,0) AS batch_count,
 CASE WHEN b.finality_status='confirmed' AND b.checked_at>now()-interval '30 seconds' THEN 'published'
 WHEN b.transaction_hash IS NOT NULL AND b.finality_status IN ('pending','confirmed') THEN 'confirming' ELSE 'awaiting' END AS publication_status
 FROM items i JOIN item_versions v ON v.item_id=i.item_id AND v.version=i.current_version
 LEFT JOIN item_batch_proofs p ON p.item_id=v.item_id AND p.version=v.version
 LEFT JOIN blockchain_batches b USING(batch_id)
 WHERE ($5='' OR v.producer_id=$5)
 ) SELECT item_id::text,producer_id,sku,name,created_at,publication_status,batch_id,batch_count FROM products
 WHERE ($1='' OR strpos(lower(name),lower($1))>0 OR strpos(lower(COALESCE(sku,'')),lower($1))>0)
 AND ($2::timestamptz IS NULL OR (created_at,item_id)<($2::timestamptz,$3::uuid))
 AND ($6='' OR publication_status=$6)
 ORDER BY created_at DESC,item_id DESC LIMIT $4`, query, before, beforeID, limit+1, owner, status)
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not load products")
		return
	}
	defer rows.Close()
	items := make([]itemListEntry, 0, limit)
	for rows.Next() {
		var item itemListEntry
		if err := rows.Scan(&item.ItemID, &item.ProducerID, &item.SKU, &item.Name, &item.CreatedAt, &item.PublicationStatus, &item.BatchID, &item.BatchCount); err != nil {
			writeError(w, r, 503, "unavailable", "Could not load products")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, r, 503, "unavailable", "Could not load products")
		return
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		next = encodeListCursor(items[len(items)-1])
	}
	writeJSONValue(w, 200, map[string]any{"items": items, "next_cursor": next})
}
