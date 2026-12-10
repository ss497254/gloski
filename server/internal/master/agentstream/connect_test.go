package agentstream

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/proto/agentv1"
)

// connectStream hands out the registration first, then waits until the test
// releases it. Send blocks at the same point so the test can observe the
// service between sending the registration response and publishing the stream.
type connectStream struct {
	agentv1.Agent_ConnectServer
	registration *agentv1.AgentMessage
	sending      chan struct{}
	released     chan struct{}
	finish       chan struct{}
	sent         chan *agentv1.MasterMessage
}

func (s *connectStream) Recv() (*agentv1.AgentMessage, error) {
	if s.registration != nil {
		message := s.registration
		s.registration = nil
		return message, nil
	}
	<-s.finish
	return nil, io.EOF
}

func (s *connectStream) Send(message *agentv1.MasterMessage) error {
	close(s.sending)
	<-s.released
	s.sent <- message
	return nil
}

func (s *connectStream) connectionCount(svc *Service) int {
	svc.mu.RLock()
	defer svc.mu.RUnlock()
	return len(svc.connections)
}

func TestConnectPublishesOnlyAfterRegisterResponse(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	registry, err := fleet.NewRegistry(db, config.MasterConfig{
		JoinToken:         "test-join-token",
		HeartbeatInterval: 10,
		DeviceTimeout:     30,
	}, "test", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(db, registry, nil, "test", 10, filepath.Join(t.TempDir(), "job-logs"))
	if err != nil {
		t.Fatal(err)
	}

	stream := &connectStream{
		registration: &agentv1.AgentMessage{
			RequestId: "register-1",
			Payload: &agentv1.AgentMessage_Register{Register: &agentv1.RegisterRequest{
				Name:      "test-device",
				JoinToken: "test-join-token",
				Protocol:  agentv1.ProtocolVersion,
			}},
		},
		sending:  make(chan struct{}),
		released: make(chan struct{}),
		finish:   make(chan struct{}),
		sent:     make(chan *agentv1.MasterMessage, 1),
	}

	// The connect hook runs just after the stream is published, before its
	// receive loop starts, so it is a safe point to inspect the connection map.
	published := make(chan struct{})
	svc.SetLifecycleHooks(func(string) { close(published) }, nil)

	connected := make(chan error, 1)
	go func() { connected <- svc.Connect(stream) }()

	<-stream.sending
	if got := stream.connectionCount(svc); got != 0 {
		t.Errorf("connections before register response = %d, want 0", got)
	}

	close(stream.released)
	<-published
	if got := stream.connectionCount(svc); got != 1 {
		t.Errorf("connections after register response = %d, want 1", got)
	}
	close(stream.finish)
	if err := <-connected; err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if response := (<-stream.sent).GetRegisterResponse(); response == nil {
		t.Fatal("first message was not the registration response")
	}
}
