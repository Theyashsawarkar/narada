package google

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// History pages mixing every kind of record, in order, across pages.
func TestR2ChangesMixedPages(t *testing.T) {
	pages := map[string]any{
		"": map[string]any{"historyId": "205", "nextPageToken": "p2", "history": []any{
			map[string]any{"id": "201", "messages": []any{map[string]string{"id": "m1", "threadId": "t1"}},
				"messagesAdded": []any{map[string]any{"message": map[string]string{"id": "m1", "threadId": "t1"}}},
				"labelsAdded":   []any{map[string]any{"message": map[string]string{"id": "m1", "threadId": "t1"}, "labelIds": []string{"STARRED"}}}},
			map[string]any{"id": "202", "messages": []any{map[string]string{"id": "m9", "threadId": "t9"}}}, // untyped
			map[string]any{"id": "203", "messages": []any{map[string]string{"id": "m2", "threadId": "t2"}},
				"labelsRemoved": []any{map[string]any{"message": map[string]string{"id": "m2", "threadId": "t2"}, "labelIds": []string{"UNREAD", "INBOX"}}}},
		}},
		"p2": map[string]any{"historyId": "210", "history": []any{
			map[string]any{"id": "209", "messages": []any{map[string]string{"id": "m3", "threadId": "t3"}},
				"messagesDeleted": []any{map[string]any{"message": map[string]string{"id": "m3", "threadId": "t3"}}}},
		}},
		"empty": nil,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(pages[r.URL.Query().Get("pageToken")])
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), gmail: srv.URL + "/gmail/v1", quota: &bucket{}}
	ch, id, err := c.Changes(context.Background(), "200")
	if err != nil || id != "210" {
		t.Fatalf("id %q err %v", id, err)
	}
	if want := []string{"t1", "t9", "t3"}; !reflect.DeepEqual(ch.Threads, want) {
		t.Errorf("threads %v want %v", ch.Threads, want)
	}
	// each with its record's place in the feed (its version)
	want := []LabelChange{{MsgID: "m1", ThreadID: "t1", Add: []string{"STARRED"}, HistoryID: 201}, {MsgID: "m2", ThreadID: "t2", Remove: []string{"UNREAD", "INBOX"}, HistoryID: 203}}
	if !reflect.DeepEqual(ch.Labels, want) {
		t.Errorf("labels %+v", ch.Labels)
	}
	// no changes: the id stays
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer srv2.Close()
	c2 := &Client{HTTP: srv2.Client(), gmail: srv2.URL + "/gmail/v1", quota: &bucket{}}
	if _, id, err := c2.Changes(context.Background(), "200"); err != nil || id != "200" {
		t.Errorf("empty feed: id %q err %v", id, err)
	}
}
