package master

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func connectFakeHostToolAgent(t *testing.T, tower *Tower, name string) (*grpc.ClientConn, agentv1.Agent_ConnectClient, string) {
	t.Helper()
	addr := fmt.Sprintf("127.0.0.1:%d", tower.cfg.Master.AgentGRPCPort)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	streamCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = conn.Close() })
	stream, err := agentv1.NewAgentClient(conn).Connect(streamCtx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: "reg-hosttool",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      name,
				Hostname:  name,
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	resp, err := stream.Recv()
	if err != nil || resp.GetRegisterResponse() == nil {
		t.Fatalf("expected RegisterResponse, got %+v (%v)", resp, err)
	}
	return conn, stream, resp.GetRegisterResponse().GetDeviceId()
}

func TestHostToolListAndActionRoutes(t *testing.T) {
	tower := newRoutesTower(t)
	_, stream, deviceID := connectFakeHostToolAgent(t, tower, "hosttool-node")

	// GET services -> agent replies with a unit list.
	go func() {
		for {
			msg, err := stream.Recv()
			if err != nil {
				return
			}
			req := msg.GetHostTool()
			if req == nil {
				continue
			}
			payload := `{"ok":true}`
			if req.GetOp() == "list" && req.GetKind() == "service" {
				payload = `[{"unit":"nginx.service","load":"loaded","active":"failed","sub":"failed","description":"nginx"}]`
			}
			_ = stream.Send(&agentv1.AgentMessage{
				RequestId: msg.GetRequestId(),
				Payload: &agentv1.AgentMessage_HostToolResult{
					HostToolResult: &agentv1.HostToolResult{Json: payload},
				},
			})
		}
	}()

	listReq := httptest.NewRequest("GET", "/api/devices/"+deviceID+"/api/services", nil)
	listReq.Host = "127.0.0.1:8080"
	listRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "nginx.service") {
		t.Fatalf("list services status=%d body=%s", listRec.Code, listRec.Body.String())
	}

	actionReq := httptest.NewRequest("POST", "/api/devices/"+deviceID+"/api/services/nginx.service/restart", nil)
	actionReq.Host = "127.0.0.1:8080"
	actionRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(actionRec, actionReq)
	if actionRec.Code != http.StatusOK || !strings.Contains(actionRec.Body.String(), `"ok":true`) {
		t.Fatalf("restart service status=%d body=%s", actionRec.Code, actionRec.Body.String())
	}

	badReq := httptest.NewRequest("POST", "/api/devices/"+deviceID+"/api/services/nginx.service/delete", nil)
	badReq.Host = "127.0.0.1:8080"
	badRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid op, got %d", badRec.Code)
	}

	// Give the server a moment to settle the stream before test cleanup.
	time.Sleep(50 * time.Millisecond)
}

func TestUserServiceRoutesPassUserKind(t *testing.T) {
	tower := newRoutesTower(t)
	_, stream, deviceID := connectFakeHostToolAgent(t, tower, "user-hosttool-node")

	kinds := make(chan string, 4)
	go func() {
		for {
			msg, err := stream.Recv()
			if err != nil {
				return
			}
			req := msg.GetHostTool()
			if req == nil {
				continue
			}
			kinds <- req.GetKind()
			payload := `{"ok":true}`
			if req.GetOp() == "list" {
				payload = `[{"unit":"app.service","load":"loaded","active":"active","sub":"running","description":"app"}]`
			}
			_ = stream.Send(&agentv1.AgentMessage{
				RequestId: msg.GetRequestId(),
				Payload: &agentv1.AgentMessage_HostToolResult{
					HostToolResult: &agentv1.HostToolResult{Json: payload},
				},
			})
		}
	}()

	listReq := httptest.NewRequest("GET", "/api/devices/"+deviceID+"/api/user-services", nil)
	listReq.Host = "127.0.0.1:8080"
	listRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "app.service") {
		t.Fatalf("list user services status=%d body=%s", listRec.Code, listRec.Body.String())
	}

	actionReq := httptest.NewRequest("POST", "/api/devices/"+deviceID+"/api/user-services/app.service/restart", nil)
	actionReq.Host = "127.0.0.1:8080"
	actionRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(actionRec, actionReq)
	if actionRec.Code != http.StatusOK || !strings.Contains(actionRec.Body.String(), `"ok":true`) {
		t.Fatalf("restart user service status=%d body=%s", actionRec.Code, actionRec.Body.String())
	}

	for i := 0; i < 2; i++ {
		select {
		case kind := <-kinds:
			if kind != "user-service" {
				t.Fatalf("host tool kind = %q, want user-service", kind)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for host tool request on the fake agent stream")
		}
	}

	// Give the server a moment to settle the stream before test cleanup.
	time.Sleep(50 * time.Millisecond)
}
