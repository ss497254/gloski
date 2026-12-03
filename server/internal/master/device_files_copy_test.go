package master

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/proto/agentv1"
)

// serveFilesLikeAnAgent answers LIST, COPY and MOVE with a real files.Service,
// the same calls the agent makes.
func serveFilesLikeAnAgent(stream agentv1.Agent_ConnectClient) {
	service := files.NewService(&config.Config{})
	for {
		msg, err := stream.Recv()
		if err != nil {
			return
		}
		request := msg.GetFileRequest()
		if request == nil {
			continue
		}
		result := &agentv1.FileResult{}
		fail := func(err error) { result.Code, result.Message = 1, err.Error() }
		switch request.GetOp() {
		case agentv1.FileOp_FILE_OP_LIST:
			listing, err := service.List(request.GetPath())
			if err != nil {
				fail(err)
				break
			}
			raw, _ := json.Marshal(listing)
			result.EntriesJson = string(raw)
		case agentv1.FileOp_FILE_OP_COPY, agentv1.FileOp_FILE_OP_MOVE:
			operation := service.Copy
			if request.GetOp() == agentv1.FileOp_FILE_OP_MOVE {
				operation = service.Move
			}
			copied, err := operation(request.GetPath(), request.GetNewPath(), request.GetConflict())
			if err != nil {
				fail(err)
				break
			}
			result.Skipped, result.Target, result.Size = copied.Skipped, copied.Target, copied.Bytes
		default:
			fail(os.ErrInvalid)
		}
		_ = stream.Send(&agentv1.AgentMessage{
			RequestId: msg.GetRequestId(),
			Payload:   &agentv1.AgentMessage_FileResult{FileResult: result},
		})
	}
}

type copyAnswer struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Code    string `json:"code"`
	Data    struct {
		Conflicts []string         `json:"conflicts"`
		Results   []copyItemResult `json:"results"`
		Copied    int              `json:"copied"`
		Skipped   int              `json:"skipped"`
		Failed    int              `json:"failed"`
	} `json:"data"`
}

func postCopy(t *testing.T, tower *Tower, deviceID string, body map[string]any) (int, copyAnswer) {
	t.Helper()
	raw, _ := json.Marshal(body)
	request := httptest.NewRequest("POST", "/api/devices/"+deviceID+"/api/files/copy", strings.NewReader(string(raw)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	tower.Router().ServeHTTP(recorder, request)
	var answer copyAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("bad JSON %q: %v", recorder.Body.String(), err)
	}
	return recorder.Code, answer
}

func TestCopyFilesRoute(t *testing.T) {
	tower := newRoutesTower(t)
	_, stream, deviceID := connectFakeHostToolAgent(t, tower, "copy-node")
	go serveFilesLikeAnAgent(stream)

	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	for _, p := range []string{filepath.Join(src, "dir"), dst} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"src/a.txt": "new-a", "src/dir/b.txt": "b", "dst/a.txt": "old-a"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	items := []string{filepath.Join(src, "a.txt"), filepath.Join(src, "dir")}

	// An existing target with no conflict choice: 409 naming it, nothing copied.
	status, answer := postCopy(t, tower, deviceID, map[string]any{"items": items, "destination": dst, "mode": "copy"})
	if status != http.StatusConflict || answer.Code != "file_exists" || len(answer.Data.Conflicts) != 1 || answer.Data.Conflicts[0] != "a.txt" {
		t.Fatalf("conflict: %d %+v", status, answer)
	}
	if _, err := os.Stat(filepath.Join(dst, "dir")); !os.IsNotExist(err) {
		t.Fatal("a 409 must not copy anything")
	}

	// Skip leaves a.txt and copies dir.
	status, answer = postCopy(t, tower, deviceID, map[string]any{"items": items, "destination": dst, "mode": "copy", "conflict": "skip"})
	if status != http.StatusOK || answer.Data.Copied != 1 || answer.Data.Skipped != 1 {
		t.Fatalf("skip: %d %+v", status, answer)
	}
	if data, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(data) != "old-a" {
		t.Fatal("skip changed the target")
	}

	// Rename keeps both.
	status, answer = postCopy(t, tower, deviceID, map[string]any{"items": items[:1], "destination": dst, "conflict": "rename"})
	if status != http.StatusOK || answer.Data.Results[0].Target != filepath.Join(dst, "a (1).txt") {
		t.Fatalf("rename: %d %+v", status, answer)
	}

	// Overwrite replaces.
	status, answer = postCopy(t, tower, deviceID, map[string]any{"items": items[:1], "destination": dst, "conflict": "overwrite"})
	if data, _ := os.ReadFile(filepath.Join(dst, "a.txt")); status != http.StatusOK || string(data) != "new-a" {
		t.Fatalf("overwrite: %d %+v %q", status, answer, data)
	}

	// Moving an item into the folder it is already in is a no-op, not a conflict.
	status, answer = postCopy(t, tower, deviceID, map[string]any{"items": items[:1], "destination": src, "mode": "move"})
	if status != http.StatusOK || answer.Data.Skipped != 1 {
		t.Fatalf("move in place: %d %+v", status, answer)
	}

	// Move with a partial failure: one item missing.
	status, answer = postCopy(t, tower, deviceID, map[string]any{
		"items": []string{filepath.Join(src, "a.txt"), filepath.Join(src, "missing")}, "destination": filepath.Join(dst, "dir"), "mode": "move",
	})
	if status != http.StatusOK || answer.Data.Copied != 1 || answer.Data.Failed != 1 || answer.Data.Results[1].Status != "error" || answer.Data.Results[1].Error == "" {
		t.Fatalf("partial move: %d %+v", status, answer)
	}
	if _, err := os.Stat(filepath.Join(src, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("moved file still at the source")
	}

	// A folder into itself is refused before anything is sent.
	status, answer = postCopy(t, tower, deviceID, map[string]any{"items": []string{src}, "destination": filepath.Join(src, "dir")})
	if status != http.StatusBadRequest || answer.Code != "copy_into_itself" {
		t.Fatalf("into itself: %d %+v", status, answer)
	}

	// A protected destination is refused by the device per item.
	status, answer = postCopy(t, tower, deviceID, map[string]any{"items": []string{filepath.Join(dst, "a.txt")}, "destination": "/etc", "conflict": "rename"})
	if status != http.StatusOK || answer.Data.Failed != 1 || answer.Data.Results[0].Code != "protected_path" {
		t.Fatalf("protected: %d %+v", status, answer)
	}

	// Bad requests.
	for _, body := range []map[string]any{
		{"items": []string{}, "destination": dst},
		{"items": items, "destination": ""},
		{"items": items, "destination": dst, "mode": "link"},
		{"items": items, "destination": dst, "conflict": "merge"},
	} {
		if status, answer := postCopy(t, tower, deviceID, body); status != http.StatusBadRequest {
			t.Errorf("%v: %d %+v", body, status, answer)
		}
	}

	// Another source device starts a copy between devices; an offline one is
	// refused at once with its reason (file_ops_test.go covers the rest).
	if status, answer := postCopy(t, tower, deviceID, map[string]any{"items": items, "destination": dst, "source_device": "another-device"}); status != http.StatusBadGateway || answer.Code != "agent_offline" {
		t.Errorf("offline source device: %d %+v", status, answer)
	}
}

func TestCopyFilesOfflineDevice(t *testing.T) {
	tower := newRoutesTower(t)
	status, answer := postCopy(t, tower, "no-such-device", map[string]any{"items": []string{"/tmp/x"}, "destination": "/tmp/y", "conflict": "skip"})
	if status < 400 || answer.Success {
		t.Fatalf("offline: %d %+v", status, answer)
	}
}
