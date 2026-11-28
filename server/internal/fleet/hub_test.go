package fleet

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestEventHubTopicSubscriptions(t *testing.T) {
	hub := NewEventHub()
	subReply := make(chan string, 1)
	hub.SetSubscribeHook(func(topic string, reply func(Event)) {
		subReply <- topic
		if topic == "stats:dev-1" {
			reply(Event{Type: "device.stats", DeviceID: "dev-1"})
		}
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeWS(w, r, func() ([]Device, error) {
			return []Device{{ID: "dev-1", Name: "alpha"}}, nil
		})
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn1, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn1.Close()
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Close()

	// Both receive initial snapshot.
	var snap Event
	if err := conn1.ReadJSON(&snap); err != nil || snap.Type != "snapshot" {
		t.Fatalf("conn1 snapshot = %+v, err=%v", snap, err)
	}
	if err := conn2.ReadJSON(&snap); err != nil || snap.Type != "snapshot" {
		t.Fatalf("conn2 snapshot = %+v, err=%v", snap, err)
	}

	// Subscribe conn1 only to stats:dev-1 and job_logs:job-1.
	if err := conn1.WriteJSON(map[string]any{
		"action": "subscribe",
		"topics": []string{"stats:dev-1", "job_logs:job-1"},
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-subReply:
		if got != "stats:dev-1" {
			t.Fatalf("first subscribe hook = %q, want stats:dev-1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscribe hook")
	}

	// conn1 receives immediate initial stats reply from subscribe hook.
	var statsEv Event
	_ = conn1.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn1.ReadJSON(&statsEv); err != nil || statsEv.Type != "device.stats" {
		t.Fatalf("conn1 stats reply = %+v, err=%v", statsEv, err)
	}
	if !hub.HasTopicPrefixSubscribers("stats:") {
		t.Fatal("expected HasTopicPrefixSubscribers(stats:) = true")
	}

	// BroadcastTopic to job_logs:job-1 goes only to conn1, not conn2.
	hub.BroadcastTopic("job_logs:job-1", Event{Type: "job.log", JobID: "job-1", Delta: "hello\n"})
	var logEv Event
	_ = conn1.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn1.ReadJSON(&logEv); err != nil || logEv.Type != "job.log" || logEv.JobID != "job-1" {
		t.Fatalf("conn1 topic event = %+v, err=%v", logEv, err)
	}

	// Global broadcast reaches conn2 (verifying conn2 did not receive job.log first).
	hub.Broadcast(Event{Type: "notification", Notification: &Notification{Level: "info", Title: "hi"}})
	var globalEv Event
	_ = conn2.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn2.ReadJSON(&globalEv); err != nil || globalEv.Type != "notification" {
		t.Fatalf("conn2 got %+v (err=%v), want notification without topic leak", globalEv, err)
	}

	// Unsubscribe stats:dev-1.
	if err := conn1.WriteJSON(map[string]any{
		"action": "unsubscribe",
		"topics": []string{"stats:dev-1"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for hub.HasTopicPrefixSubscribers("stats:") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.HasTopicPrefixSubscribers("stats:") {
		t.Fatal("expected HasTopicPrefixSubscribers(stats:) = false after unsubscribe")
	}

	// BroadcastTopics delivers once even if a client is subscribed to multiple matching topics.
	if err := conn1.WriteJSON(map[string]any{
		"action": "subscribe",
		"topics": []string{"stats:dev-1", "fleet:stats"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(time.Second)
	for !hub.HasTopicSubscribers("fleet:stats") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Drain immediate subscribe-hook reply for stats:dev-1.
	_ = conn1.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn1.ReadJSON(&statsEv); err != nil {
		t.Fatalf("conn1 drain stats reply err=%v", err)
	}

	hub.BroadcastTopics([]string{"stats:dev-1", "fleet:stats"}, Event{Type: "device.stats", DeviceID: "dev-1"})
	_ = conn1.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn1.ReadJSON(&statsEv); err != nil || statsEv.Type != "device.stats" {
		t.Fatalf("conn1 BroadcastTopics = %+v, err=%v", statsEv, err)
	}
	// Send notification after BroadcastTopics; conn1 must see notification next (no duplicate stats).
	hub.Broadcast(Event{Type: "notification", Notification: &Notification{Level: "info", Title: "after"}})
	_ = conn1.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn1.ReadJSON(&globalEv); err != nil || globalEv.Type != "notification" {
		t.Fatalf("conn1 got %+v (err=%v), want notification (no duplicate BroadcastTopics delivery)", globalEv, err)
	}
	// conn2 (not subscribed to stats or fleet:stats) must only get the notification.
	_ = conn2.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn2.ReadJSON(&globalEv); err != nil || globalEv.Type != "notification" {
		t.Fatalf("conn2 got %+v (err=%v), want notification without stats leak", globalEv, err)
	}
}
