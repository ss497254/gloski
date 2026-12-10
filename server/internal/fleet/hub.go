package fleet

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ss497254/gloski/internal/logger"
)

const (
	wsWriteTimeout = 10 * time.Second
	wsPongTimeout  = 60 * time.Second
	wsPingInterval = 25 * time.Second
)

// EventHub fans fleet, job, log-delta, and stats events out to connected
// dashboards over one global WebSocket.
type EventHub struct {
	mu      sync.RWMutex
	clients map[*wsClient]struct{}
	// topicCounts is the number of clients subscribed to each topic, kept in
	// step on subscribe/unsubscribe/disconnect/evict so HasTopicSubscribers
	// is O(1) instead of scanning every client's topics (SyncStatsStreams
	// asks once per device on every change).
	topicCounts     map[string]int
	onSubscribe     func(topic string, reply func(Event))
	onTopicsChanged func()
}

type wsClient struct {
	conn   *websocket.Conn
	send   chan []byte
	topics map[string]bool
}

type wsControlMessage struct {
	Action string   `json:"action"`
	Topics []string `json:"topics"`
}

// NewEventHub creates a fleet event hub.
func NewEventHub() *EventHub {
	return &EventHub{
		clients:     make(map[*wsClient]struct{}),
		topicCounts: make(map[string]int),
	}
}

// Clients returns the number of connected dashboards.
func (h *EventHub) Clients() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// decTopicLocked drops one subscription count. Caller must hold mu (write).
func (h *EventHub) decTopicLocked(topic string) {
	if h.topicCounts[topic] <= 1 {
		delete(h.topicCounts, topic)
	} else {
		h.topicCounts[topic]--
	}
}

// SetSubscribeHook installs a callback invoked whenever a client subscribes to a topic.
func (h *EventHub) SetSubscribeHook(fn func(topic string, reply func(Event))) {
	h.mu.Lock()
	h.onSubscribe = fn
	h.mu.Unlock()
}

// SetTopicsChangedHook installs a callback invoked whenever any client subscribes,
// unsubscribes, or disconnects while holding topic subscriptions.
func (h *EventHub) SetTopicsChangedHook(fn func()) {
	h.mu.Lock()
	h.onTopicsChanged = fn
	h.mu.Unlock()
}

// HasTopicSubscribers reports whether any client is subscribed to topic.
func (h *EventHub) HasTopicSubscribers(topic string) bool {
	if topic == "" {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.topicCounts[topic] > 0
}

// HasTopicPrefixSubscribers reports whether any client is subscribed to a topic
// starting with prefix. Distinct topics are few (one per device plus a
// handful of globals), so scanning the counts map is far cheaper than
// scanning every client's topics.
func (h *EventHub) HasTopicPrefixSubscribers(prefix string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for topic := range h.topicCounts {
		if len(topic) >= len(prefix) && topic[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

// Broadcast sends an event to all connected dashboards. Slow clients are
// dropped rather than blocking the heartbeat path.
func (h *EventHub) Broadcast(ev Event) {
	h.sendFiltered(ev, nil)
}

// BroadcastTopic sends an event only to dashboards subscribed to topic.
func (h *EventHub) BroadcastTopic(topic string, ev Event) {
	if topic == "" || !h.HasTopicSubscribers(topic) {
		return
	}
	h.sendFiltered(ev, func(c *wsClient) bool {
		return c.topics[topic]
	})
}

// BroadcastTopics sends an event once to any dashboard subscribed to at least
// one of topics.
func (h *EventHub) BroadcastTopics(topics []string, ev Event) {
	if len(topics) == 0 {
		return
	}
	h.sendFiltered(ev, func(c *wsClient) bool {
		for _, topic := range topics {
			if topic != "" && c.topics[topic] {
				return true
			}
		}
		return false
	})
}

func (h *EventHub) sendFiltered(ev Event, match func(*wsClient) bool) {
	h.mu.RLock()
	hasRecipient := false
	for client := range h.clients {
		if match == nil || match(client) {
			hasRecipient = true
			break
		}
	}
	h.mu.RUnlock()
	if !hasRecipient {
		return
	}

	data, err := json.Marshal(ev)
	if err != nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	for client := range h.clients {
		if match != nil && !match(client) {
			continue
		}
		select {
		case client.send <- data:
		default:
			// The read loop owns closing the send channel after the
			// connection fails, so only evict and close the socket here.
			delete(h.clients, client)
			for topic := range client.topics {
				h.decTopicLocked(topic)
			}
			client.conn.Close()
		}
	}
}

// ServeWS upgrades an HTTP request and streams fleet events.
func (h *EventHub) ServeWS(w http.ResponseWriter, r *http.Request, snapshot func() ([]Device, error)) {
	upgrader := websocket.Upgrader{
		ReadBufferSize:  2048,
		WriteBufferSize: 8192,
		// Origin is enforced by the master's httpapi.SameOrigin middleware.
		CheckOrigin: func(*http.Request) bool { return true },
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Debug("Fleet websocket upgrade failed: %v", err)
		return
	}

	client := &wsClient{
		conn:   conn,
		send:   make(chan []byte, 128),
		topics: make(map[string]bool),
	}

	// Send the current fleet immediately so a new dashboard does not wait for
	// the next heartbeat.
	if list, err := snapshot(); err == nil {
		if data, err := json.Marshal(Event{Type: "snapshot", Devices: list}); err == nil {
			client.send <- data
		}
	}

	h.mu.Lock()
	h.clients[client] = struct{}{}
	h.mu.Unlock()

	go h.writeLoop(client)
	h.readLoop(client)
}

func (h *EventHub) writeLoop(client *wsClient) {
	ticker := time.NewTicker(wsPingInterval)
	defer ticker.Stop()
	// Unblock the read loop if writing fails first.
	defer client.conn.Close()

	for {
		select {
		case data, ok := <-client.send:
			if !ok {
				return
			}
			client.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			if err := client.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ticker.C:
			client.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			if err := client.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (h *EventHub) readLoop(client *wsClient) {
	defer func() {
		h.mu.Lock()
		hadTopics := len(client.topics) > 0
		for topic := range client.topics {
			h.decTopicLocked(topic)
		}
		delete(h.clients, client)
		close(client.send)
		changedHook := h.onTopicsChanged
		h.mu.Unlock()
		client.conn.Close()
		if hadTopics && changedHook != nil {
			changedHook()
		}
	}()

	client.conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
	client.conn.SetPongHandler(func(string) error {
		client.conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
		return nil
	})

	reply := func(ev Event) {
		data, err := json.Marshal(ev)
		if err != nil {
			return
		}
		h.mu.RLock()
		_, alive := h.clients[client]
		if alive {
			select {
			case client.send <- data:
			default:
			}
		}
		h.mu.RUnlock()
	}

	for {
		msgType, raw, err := client.conn.ReadMessage()
		if err != nil {
			return
		}
		// Refresh read deadline on any client control message as well.
		client.conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
		if msgType != websocket.TextMessage {
			continue
		}
		var ctrl wsControlMessage
		if json.Unmarshal(raw, &ctrl) != nil || len(ctrl.Topics) == 0 {
			continue
		}
		var newlySubscribed []string
		topicsChanged := false
		h.mu.Lock()
		switch ctrl.Action {
		case "subscribe":
			for _, t := range ctrl.Topics {
				if t != "" && !client.topics[t] {
					client.topics[t] = true
					h.topicCounts[t]++
					newlySubscribed = append(newlySubscribed, t)
					topicsChanged = true
				}
			}
		case "unsubscribe":
			for _, t := range ctrl.Topics {
				if client.topics[t] {
					delete(client.topics, t)
					h.decTopicLocked(t)
					topicsChanged = true
				}
			}
		}
		hook := h.onSubscribe
		changedHook := h.onTopicsChanged
		h.mu.Unlock()

		if hook != nil {
			for _, topic := range newlySubscribed {
				hook(topic, reply)
			}
		}
		if topicsChanged && changedHook != nil {
			changedHook()
		}
	}
}
