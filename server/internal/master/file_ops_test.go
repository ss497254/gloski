package master

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/internal/peertransfer"
	"github.com/ss497254/gloski/proto/agentv1"
)

// fakePeerAgent answers the file requests, transfers and direct-transfer
// commands of a copy between devices with the same packages the agent uses
// (files and peertransfer), over a real stream to a test master.
type fakePeerAgent struct {
	stream  agentv1.Agent_ConnectClient
	files   *files.Service
	peers   *peertransfer.Server
	master  string // http://127.0.0.1:<agent port>
	sendMu  sync.Mutex
	address []string // addresses ServeTransfer reports
	// slow delays every read of incoming file bytes, so a copy can be
	// cancelled while it runs.
	slow time.Duration
}

func startFakePeerAgent(t *testing.T, tower *Tower, name string, addresses []string, slow ...time.Duration) (*fakePeerAgent, string) {
	t.Helper()
	_, stream, deviceID := connectFakeHostToolAgent(t, tower, name)
	agent := &fakePeerAgent{
		stream:  stream,
		files:   files.NewService(&config.Config{}),
		peers:   peertransfer.NewServer(),
		master:  fmt.Sprintf("http://127.0.0.1:%d", tower.cfg.Master.AgentGRPCPort),
		address: addresses,
	}
	if len(slow) > 0 {
		agent.slow = slow[0]
	}
	go agent.loop()
	return agent, deviceID
}

func (a *fakePeerAgent) send(message *agentv1.AgentMessage) {
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	_ = a.stream.Send(message)
}

func (a *fakePeerAgent) loop() {
	for {
		msg, err := a.stream.Recv()
		if err != nil {
			return
		}
		id := msg.GetRequestId()
		switch payload := msg.GetPayload().(type) {
		case *agentv1.MasterMessage_FileRequest:
			go a.file(id, payload.FileRequest)
		case *agentv1.MasterMessage_FileTransfer:
			go a.transfer(id, payload.FileTransfer)
		case *agentv1.MasterMessage_ServeTransfer:
			go a.serve(id, payload.ServeTransfer)
		case *agentv1.MasterMessage_PullTransfer:
			go a.pull(id, payload.PullTransfer)
		}
	}
}

func metaOf(meta *agentv1.FileMeta) (os.FileMode, time.Time) {
	if meta == nil {
		return 0, time.Time{}
	}
	return os.FileMode(meta.GetMode()), time.Unix(0, meta.GetModTimeUnixNano())
}

func (a *fakePeerAgent) file(id string, request *agentv1.FileRequest) {
	result := &agentv1.FileResult{}
	var err error
	switch request.GetOp() {
	case agentv1.FileOp_FILE_OP_LIST:
		var listing *files.ListResponse
		if listing, err = a.files.List(request.GetPath()); err == nil {
			raw, _ := json.Marshal(listing)
			result.EntriesJson = string(raw)
		}
	case agentv1.FileOp_FILE_OP_DELETE:
		err = a.files.Delete(request.GetPath())
	case agentv1.FileOp_FILE_OP_MKDIR:
		err = a.files.MkdirCopy(request.GetPath())
	case agentv1.FileOp_FILE_OP_RENAME:
		err = a.files.Rename(request.GetPath(), request.GetNewPath())
	case agentv1.FileOp_FILE_OP_SYMLINK:
		err = a.files.SymlinkCopy(request.GetPath(), request.GetNewPath())
	case agentv1.FileOp_FILE_OP_SET_META:
		mode, modTime := metaOf(request.GetMeta())
		err = a.files.SetMetaCopy(request.GetPath(), mode, modTime)
	default:
		err = os.ErrInvalid
	}
	if err != nil {
		result = &agentv1.FileResult{Code: 1, Message: err.Error()}
	}
	a.send(&agentv1.AgentMessage{RequestId: id, Payload: &agentv1.AgentMessage_FileResult{FileResult: result}})
}

type slowReader struct {
	reader io.Reader
	delay  time.Duration
}

func (s *slowReader) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	if len(p) > 16<<10 {
		p = p[:16<<10]
	}
	return s.reader.Read(p)
}

func (a *fakePeerAgent) receive(dst string, body io.Reader, meta *agentv1.FileMeta) (int64, error) {
	if a.slow > 0 {
		body = &slowReader{reader: body, delay: a.slow}
	}
	mode, modTime := metaOf(meta)
	return a.files.ReceiveCopy(dst, body, mode, modTime)
}

func (a *fakePeerAgent) transfer(id string, request *agentv1.FileTransfer) {
	endpoint := a.master + "/agent/transfer/" + request.GetTransferId()
	err := func() error {
		switch request.GetDirection() {
		case agentv1.FileTransferDirection_FILE_TRANSFER_DIRECTION_DOWNLOAD:
			file, err := os.Open(request.GetPath())
			if err != nil {
				return err
			}
			defer file.Close()
			response, err := http.Post(endpoint, "application/octet-stream", file)
			if err != nil {
				return err
			}
			response.Body.Close()
			return nil
		default:
			response, err := http.Get(endpoint)
			if err != nil {
				return err
			}
			defer response.Body.Close()
			_, err = a.receive(request.GetPath(), response.Body, request.GetMeta())
			return err
		}
	}()
	result := &agentv1.FileResult{}
	if err != nil {
		result = &agentv1.FileResult{Code: 1, Message: err.Error()}
	}
	a.send(&agentv1.AgentMessage{RequestId: id, Payload: &agentv1.AgentMessage_FileResult{FileResult: result}})
}

func (a *fakePeerAgent) serve(id string, request *agentv1.ServeTransfer) {
	if request.GetStop() {
		a.peers.Stop(request.GetTransferId())
		return
	}
	reply := &agentv1.ServeTransferReply{Addresses: a.address}
	port, size, err := a.peers.Serve(request.GetTransferId(), request.GetPath(), time.Duration(request.GetIdleTimeoutSec())*time.Second)
	if err != nil {
		reply.Error = err.Error()
	}
	reply.Port, reply.Size = int32(port), size
	a.send(&agentv1.AgentMessage{RequestId: id, Payload: &agentv1.AgentMessage_ServeTransferReply{ServeTransferReply: reply}})
}

func (a *fakePeerAgent) pull(id string, request *agentv1.PullTransfer) {
	outcome := peertransfer.Pull(context.Background(), request.GetTransferId(), request.GetAddresses(),
		time.Duration(request.GetDialTimeoutMs())*time.Millisecond,
		func(body io.Reader) (int64, error) { return a.receive(request.GetPath(), body, request.GetMeta()) },
		func(n int64) {
			a.send(&agentv1.AgentMessage{RequestId: id, Payload: &agentv1.AgentMessage_TransferProgress{TransferProgress: &agentv1.TransferProgress{Bytes: n}}})
		})
	result := &agentv1.PullTransferResult{Bytes: outcome.Bytes, NotStarted: outcome.NotStarted, Address: outcome.Address}
	if outcome.Err != nil {
		result.Error = outcome.Err.Error()
	}
	a.send(&agentv1.AgentMessage{RequestId: id, Payload: &agentv1.AgentMessage_PullTransferResult{PullTransferResult: result}})
}

type apiAnswer struct {
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Code    string          `json:"code"`
	Data    json.RawMessage `json:"data"`
}

func callAPI(t *testing.T, tower *Tower, method, target string, body any) (int, apiAnswer) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	request := httptest.NewRequest(method, target, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	tower.Router().ServeHTTP(recorder, request)
	var answer apiAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%s %s: bad JSON %q: %v", method, target, recorder.Body.String(), err)
	}
	return recorder.Code, answer
}

// startCrossCopy posts a copy to target with items on source and returns the
// operation from the 202 answer.
func startCrossCopy(t *testing.T, tower *Tower, source, target string, body map[string]any) fileOpView {
	t.Helper()
	body["source_device"] = source
	status, answer := callAPI(t, tower, "POST", "/api/devices/"+target+"/api/files/copy", body)
	if status != http.StatusAccepted {
		t.Fatalf("start: %d %+v", status, answer)
	}
	var view fileOpView
	if err := json.Unmarshal(answer.Data, &view); err != nil || view.ID == "" {
		t.Fatalf("start: no operation in %s", answer.Data)
	}
	return view
}

func waitFileOp(t *testing.T, tower *Tower, id string, until func(fileOpView) bool) fileOpView {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		status, answer := callAPI(t, tower, "GET", "/api/file-ops/"+id, nil)
		if status != http.StatusOK {
			t.Fatalf("get op: %d %+v", status, answer)
		}
		var view fileOpView
		if err := json.Unmarshal(answer.Data, &view); err != nil {
			t.Fatalf("get op: %v in %s", err, answer.Data)
		}
		if until(view) {
			return view
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("operation %s did not reach the expected state", id)
	return fileOpView{}
}

func finished(view fileOpView) bool { return view.State != fileOpRunning }

func mustWrite(t *testing.T, path, content string, mode os.FileMode, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func noPartFiles(t *testing.T, root string) {
	t.Helper()
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && strings.Contains(info.Name(), files.PartSuffix) {
			t.Errorf("part file left behind: %s", path)
		}
		return nil
	})
}

func TestCopyBetweenDevicesThroughMaster(t *testing.T) {
	tower := newRoutesTower(t)
	tower.directTransfersOff.Store(true)
	_, sourceID := startFakePeerAgent(t, tower, "copy-a", nil)
	_, targetID := startFakePeerAgent(t, tower, "copy-b", nil)

	root := t.TempDir()
	src, dst := filepath.Join(root, "a"), filepath.Join(root, "b")
	stamp := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	big := strings.Repeat("0123456789abcdef", 1<<16) // 1 MiB
	mustWrite(t, filepath.Join(src, "tree", "a.txt"), "alpha", 0o640, stamp)
	mustWrite(t, filepath.Join(src, "tree", "sub", "big.bin"), big, 0o755, stamp.Add(time.Hour))
	mustWrite(t, filepath.Join(src, "single.txt"), "single", 0o600, stamp)
	mustWrite(t, filepath.Join(src, "tree", "empty"), "", 0o644, stamp)
	if err := os.Symlink("a.txt", filepath.Join(src, "tree", "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(src, "tree", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "tree", "sub"), 0o711); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(src, "tree", "sub"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	items := []string{filepath.Join(src, "tree"), filepath.Join(src, "single.txt")}

	op := startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": items, "destination": dst})
	if op.Path != fileOpMaster || op.PathReason == "" {
		t.Errorf("path = %q (%q), want master with a reason", op.Path, op.PathReason)
	}
	view := waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone || view.FilesDone != 4 || view.FilesTotal != 4 || view.BytesDone != int64(5+len(big)+6) {
		t.Fatalf("operation: %+v", view)
	}
	if len(view.Skipped) != 1 || !strings.HasSuffix(view.Skipped[0].Path, "/pipe") {
		t.Errorf("skipped = %+v, want the pipe", view.Skipped)
	}

	check := func(rel, content string, mode os.FileMode, modTime time.Time) {
		t.Helper()
		path := filepath.Join(dst, rel)
		data, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || statErr != nil || string(data) != content {
			t.Fatalf("%s: %v %v (%d bytes)", rel, err, statErr, len(data))
		}
		if info.Mode().Perm() != mode || !info.ModTime().Equal(modTime) {
			t.Errorf("%s: mode %v time %v, want %v %v", rel, info.Mode().Perm(), info.ModTime(), mode, modTime)
		}
	}
	check("tree/a.txt", "alpha", 0o640, stamp)
	check("tree/sub/big.bin", big, 0o755, stamp.Add(time.Hour))
	check("single.txt", "single", 0o600, stamp)
	check("tree/empty", "", 0o644, stamp)
	if link, err := os.Readlink(filepath.Join(dst, "tree", "link")); err != nil || link != "a.txt" {
		t.Errorf("symlink: %q %v", link, err)
	}
	if info, err := os.Stat(filepath.Join(dst, "tree", "sub")); err != nil || info.Mode().Perm() != 0o711 || !info.ModTime().Equal(stamp) {
		t.Errorf("folder meta: %v %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "tree", "pipe")); !os.IsNotExist(err) {
		t.Error("the pipe must not be copied")
	}
	noPartFiles(t, dst)

	// Again with no conflict choice: 409 with both names, nothing started.
	status, answer := callAPI(t, tower, "POST", "/api/devices/"+targetID+"/api/files/copy",
		map[string]any{"items": items, "destination": dst, "source_device": sourceID})
	var conflicts struct {
		Conflicts []string `json:"conflicts"`
	}
	_ = json.Unmarshal(answer.Data, &conflicts)
	if status != http.StatusConflict || answer.Code != "file_exists" || len(conflicts.Conflicts) != 2 {
		t.Fatalf("conflict: %d %+v", status, answer)
	}

	// Keep both: numbered names.
	op = startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": items, "destination": dst, "conflict": "rename"})
	view = waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone || view.Results[0].Target != filepath.Join(dst, "tree (1)") || view.Results[1].Target != filepath.Join(dst, "single (1).txt") {
		t.Fatalf("rename: %+v", view)
	}
	check("tree (1)/a.txt", "alpha", 0o640, stamp)

	// Skip leaves the target alone.
	mustWrite(t, filepath.Join(src, "tree", "a.txt"), "changed", 0o640, stamp)
	op = startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": items, "destination": dst, "conflict": "skip"})
	view = waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone || view.Results[0].Status != "skipped" || view.FilesDone != 0 {
		t.Fatalf("skip: %+v", view)
	}
	check("tree/a.txt", "alpha", 0o640, stamp)

	// Overwrite merges into the existing folder.
	op = startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": items[:1], "destination": dst, "conflict": "overwrite"})
	view = waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone {
		t.Fatalf("overwrite: %+v", view)
	}
	check("tree/a.txt", "changed", 0o640, stamp)
	noPartFiles(t, dst)

	// Move: the source goes once the copy is complete.
	op = startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": []string{filepath.Join(src, "single.txt")}, "destination": filepath.Join(dst, "tree"), "mode": "move"})
	view = waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone || view.Results[0].Status != "ok" {
		t.Fatalf("move: %+v", view)
	}
	if _, err := os.Stat(filepath.Join(src, "single.txt")); !os.IsNotExist(err) {
		t.Error("moved file still on the source")
	}
	check("tree/single.txt", "single", 0o600, stamp)

	// A move that skipped something keeps the source.
	op = startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": items[:1], "destination": filepath.Join(dst, "tree"), "mode": "move"})
	view = waitFileOp(t, tower, op.ID, finished)
	if view.Results[0].Status != "error" {
		t.Fatalf("move with a skipped pipe: %+v", view)
	}
	if _, err := os.Stat(filepath.Join(src, "tree", "a.txt")); err != nil {
		t.Error("a move that skipped a file must keep the source")
	}

	// The list holds every operation, newest first.
	status, answer = callAPI(t, tower, "GET", "/api/file-ops", nil)
	var list []fileOpView
	_ = json.Unmarshal(answer.Data, &list)
	if status != http.StatusOK || len(list) != 6 || list[0].ID != op.ID {
		t.Fatalf("list: %d %d ops", status, len(list))
	}
}

func TestCopyBetweenDevicesDirect(t *testing.T) {
	tower := newRoutesTower(t)
	_, sourceID := startFakePeerAgent(t, tower, "direct-a", []string{"127.0.0.1"})
	_, targetID := startFakePeerAgent(t, tower, "direct-b", nil)

	root := t.TempDir()
	stamp := time.Date(2023, 1, 2, 3, 4, 5, 0, time.UTC)
	mustWrite(t, filepath.Join(root, "a", "dir", "x.txt"), "direct bytes", 0o644, stamp)
	mustWrite(t, filepath.Join(root, "a", "dir", "empty"), "", 0o600, stamp)
	if err := os.MkdirAll(filepath.Join(root, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	op := startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": []string{filepath.Join(root, "a", "dir")}, "destination": filepath.Join(root, "b")})
	view := waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone || view.Path != fileOpDirect || view.PathReason != "" || view.BytesDone != 12 {
		t.Fatalf("direct: %+v", view)
	}
	if data, err := os.ReadFile(filepath.Join(root, "b", "dir", "x.txt")); err != nil || string(data) != "direct bytes" {
		t.Fatalf("copied: %q %v", data, err)
	}
	if info, err := os.Stat(filepath.Join(root, "b", "dir", "empty")); err != nil || info.Size() != 0 || info.Mode().Perm() != 0o600 || !info.ModTime().Equal(stamp) {
		t.Fatalf("empty file: %v %v", info, err)
	}
	noPartFiles(t, filepath.Join(root, "b"))
}

func TestCopyBetweenDevicesFallsBackToMaster(t *testing.T) {
	old := peerDialTimeout
	peerDialTimeout = 200 * time.Millisecond
	defer func() { peerDialTimeout = old }()

	tower := newRoutesTower(t)
	// TEST-NET-1 is never routed: the target cannot reach the source.
	_, sourceID := startFakePeerAgent(t, tower, "fallback-a", []string{"192.0.2.1"})
	_, targetID := startFakePeerAgent(t, tower, "fallback-b", nil)

	root := t.TempDir()
	stamp := time.Date(2023, 1, 2, 3, 4, 5, 0, time.UTC)
	mustWrite(t, filepath.Join(root, "a", "one.txt"), "one", 0o644, stamp)
	mustWrite(t, filepath.Join(root, "a", "two.txt"), "two", 0o644, stamp)
	if err := os.MkdirAll(filepath.Join(root, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	op := startCrossCopy(t, tower, sourceID, targetID, map[string]any{
		"items": []string{filepath.Join(root, "a", "one.txt"), filepath.Join(root, "a", "two.txt")}, "destination": filepath.Join(root, "b"),
	})
	view := waitFileOp(t, tower, op.ID, finished)
	if view.State != fileOpDone || view.Path != fileOpMaster || !strings.Contains(view.PathReason, "could not reach") || view.FilesDone != 2 {
		t.Fatalf("fallback: %+v", view)
	}
	for _, name := range []string{"one.txt", "two.txt"} {
		if data, err := os.ReadFile(filepath.Join(root, "b", name)); err != nil || string(data) != strings.TrimSuffix(name, ".txt") {
			t.Fatalf("%s: %q %v", name, data, err)
		}
	}
}

func TestCancelCopyBetweenDevicesLeavesNothingUnderTheRealName(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%v", direct), func(t *testing.T) {
			tower := newRoutesTower(t)
			tower.directTransfersOff.Store(!direct)
			_, sourceID := startFakePeerAgent(t, tower, "cancel-a", []string{"127.0.0.1"})
			_, targetID := startFakePeerAgent(t, tower, "cancel-b", nil, 5*time.Millisecond)

			root := t.TempDir()
			big := strings.Repeat("x", 8<<20)
			mustWrite(t, filepath.Join(root, "a", "folder", "big.bin"), big, 0o644, time.Now())
			mustWrite(t, filepath.Join(root, "a", "big.bin"), big, 0o644, time.Now())
			dst := filepath.Join(root, "b")
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}

			for _, item := range []string{"folder", "big.bin"} {
				op := startCrossCopy(t, tower, sourceID, targetID, map[string]any{"items": []string{filepath.Join(root, "a", item)}, "destination": dst})
				waitFileOp(t, tower, op.ID, func(view fileOpView) bool { return view.BytesDone > 0 || view.State != fileOpRunning })
				if status, answer := callAPI(t, tower, "POST", "/api/file-ops/"+op.ID+"/cancel", nil); status != http.StatusOK {
					t.Fatalf("cancel: %d %+v", status, answer)
				}
				view := waitFileOp(t, tower, op.ID, finished)
				if view.State != fileOpCancelled || view.Code != "file_op_cancelled" {
					t.Fatalf("%s: %+v", item, view)
				}
				if _, err := os.Lstat(filepath.Join(dst, item)); !os.IsNotExist(err) {
					t.Fatalf("%s exists under its real name after a cancel", item)
				}
				// The target removes its part file when the bytes stop.
				deadline := time.Now().Add(5 * time.Second)
				for {
					entries, _ := os.ReadDir(dst)
					if len(entries) == 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("left behind after cancel: %v", entries)
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
		})
	}
}

func TestCrossDeviceCopyRefusesOfflineDevice(t *testing.T) {
	tower := newRoutesTower(t)
	_, targetID := startFakePeerAgent(t, tower, "online-b", nil)
	status, answer := callAPI(t, tower, "POST", "/api/devices/"+targetID+"/api/files/copy",
		map[string]any{"items": []string{"/tmp/x"}, "destination": "/tmp", "source_device": "missing-device"})
	if status != http.StatusBadGateway || answer.Code != "agent_offline" {
		t.Fatalf("offline source: %d %+v", status, answer)
	}
	if status, _ := callAPI(t, tower, "GET", "/api/file-ops/nope", nil); status != http.StatusNotFound {
		t.Fatalf("unknown op: %d", status)
	}
	if status, _ := callAPI(t, tower, "POST", "/api/file-ops/nope/cancel", nil); status != http.StatusNotFound {
		t.Fatalf("cancel unknown op: %d", status)
	}
}

func TestFileOpManagerPrunes(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	manager := newFileOpManager(nil)
	manager.now = func() time.Time { return now }
	manager.keepCount = 2

	running := manager.add(fileOpView{}, func() {})
	var finishedOps []*fileOperation
	for i := 0; i < 3; i++ {
		now = now.Add(time.Minute)
		op := manager.add(fileOpView{}, func() {})
		manager.finish(op, fileOpDone, "", "")
		finishedOps = append(finishedOps, op)
	}
	ids := func() map[string]bool {
		out := map[string]bool{}
		for _, view := range manager.list() {
			out[view.ID] = true
		}
		return out
	}
	kept := ids()
	if len(kept) != 3 || !kept[running.snapshot().ID] || kept[finishedOps[0].snapshot().ID] {
		t.Fatalf("count prune kept %v", kept)
	}
	now = now.Add(2 * time.Hour)
	kept = ids()
	if len(kept) != 1 || !kept[running.snapshot().ID] {
		t.Fatalf("age prune kept %v; a running operation must stay", kept)
	}
}

func TestFileOpPublishIsThrottled(t *testing.T) {
	var mu sync.Mutex
	var published []fileOpView
	manager := newFileOpManager(func(view fileOpView) {
		mu.Lock()
		published = append(published, view)
		mu.Unlock()
	})
	op := manager.add(fileOpView{}, func() {})
	for i := 1; i <= 50; i++ {
		n := int64(i)
		op.update(false, func(view *fileOpView) { view.BytesDone = n })
	}
	mu.Lock()
	burst := len(published)
	mu.Unlock()
	if burst > 2 {
		t.Fatalf("%d events for a burst of updates, want at most 2", burst)
	}
	// The last value still arrives once the gap has passed.
	time.Sleep(2 * fileOpPublishGap)
	mu.Lock()
	last := published[len(published)-1].BytesDone
	mu.Unlock()
	if last != 50 {
		t.Fatalf("last published bytes = %d, want 50", last)
	}
	// A state change is sent at once.
	manager.finish(op, fileOpDone, "", "")
	mu.Lock()
	defer mu.Unlock()
	if published[len(published)-1].State != fileOpDone {
		t.Fatal("finish was not published at once")
	}
}
