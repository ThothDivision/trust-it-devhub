package main

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestListOptions(t *testing.T) {
	q, limit, cursor, err := listOptions(url.Values{"q": {" Coffee SKU-42 "}})
	if err != nil || q != "Coffee SKU-42" || limit != 50 || cursor != nil {
		t.Fatalf("unexpected options: %q %d %v %v", q, limit, cursor, err)
	}
	for _, v := range []url.Values{{"limit": {"0"}}, {"limit": {"101"}}, {"limit": {"abc"}}, {"cursor": {"bad"}}, {"q": {strings.Repeat("x", 501)}}} {
		if _, _, _, err := listOptions(v); err == nil {
			t.Fatalf("accepted invalid options: %v", v)
		}
	}
	item := itemListEntry{ItemID: "9f25d386-9ae8-4a25-9e21-65d984ecff17", CreatedAt: time.Now().UTC()}
	_, _, c, err := listOptions(url.Values{"cursor": {encodeListCursor(item)}})
	if err != nil || c.ItemID != item.ItemID || !c.CreatedAt.Equal(item.CreatedAt) {
		t.Fatalf("cursor roundtrip failed: %v %v", c, err)
	}
}
