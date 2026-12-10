package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/ss497254/gloski/internal/peertransfer"
	"github.com/ss497254/gloski/proto/agentv1"
)

// errNotAFile refuses to serve a folder: a copy between devices sends folders
// file by file.
var errNotAFile = errors.New("cannot transfer a directory")

// fileMeta turns the protocol's FileMeta into a mode and time; nil gives
// zero values, which leave the file's own alone.
func fileMeta(meta *agentv1.FileMeta) (os.FileMode, time.Time) {
	if meta == nil {
		return 0, time.Time{}
	}
	var modTime time.Time
	if nanos := meta.GetModTimeUnixNano(); nanos != 0 {
		modTime = time.Unix(0, nanos)
	}
	return os.FileMode(meta.GetMode()), modTime
}

// handleServeTransfer opens a short-lived listener so a peer device can fetch
// one file directly, and tells the master where it is. A stop request closes
// it early (the copy was cancelled).
func (rt *Runtime) handleServeTransfer(ctx context.Context, id string, request *agentv1.ServeTransfer) {
	if request.GetStop() {
		rt.peers.Stop(request.GetTransferId())
		return
	}
	reply := &agentv1.ServeTransferReply{}
	absPath, info, err := rt.files.GetFileInfo(request.GetPath())
	if err == nil && info.IsDir() {
		err = errNotAFile
	}
	if err == nil {
		idle := time.Duration(request.GetIdleTimeoutSec()) * time.Second
		var port int
		port, reply.Size, err = rt.peers.Serve(request.GetTransferId(), absPath, idle)
		reply.Port = int32(port)
		reply.Addresses = peertransfer.Addresses()
	}
	if err != nil {
		reply.Error = err.Error()
		logCommandFailure(ctx, "serve_transfer", id, request.GetPath()+": "+err.Error())
	}
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload:   &agentv1.AgentMessage_ServeTransferReply{ServeTransferReply: reply},
	})
}

// handlePullTransfer fetches one file from a peer device and writes it as a
// copy target, reporting progress while it arrives.
func (rt *Runtime) handlePullTransfer(ctx context.Context, id string, request *agentv1.PullTransfer) {
	mode, modTime := fileMeta(request.GetMeta())
	write := func(body io.Reader) (int64, error) {
		return rt.files.ReceiveCopy(request.GetPath(), body, mode, modTime)
	}
	progress := func(bytes int64) {
		_ = rt.send(&agentv1.AgentMessage{
			RequestId: id,
			Payload:   &agentv1.AgentMessage_TransferProgress{TransferProgress: &agentv1.TransferProgress{Bytes: bytes}},
		})
	}
	dial := time.Duration(request.GetDialTimeoutMs()) * time.Millisecond
	// The pull is not tied to the command context: the master stops it by
	// closing the source's listener, which breaks the read.
	outcome := peertransfer.Pull(context.Background(), request.GetTransferId(), request.GetAddresses(), dial, write, progress)
	result := &agentv1.PullTransferResult{Bytes: outcome.Bytes, NotStarted: outcome.NotStarted, Address: outcome.Address}
	if outcome.Err != nil {
		result.Error = outcome.Err.Error()
		logCommandFailure(ctx, "pull_transfer", id, request.GetPath()+": "+outcome.Err.Error())
	}
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload:   &agentv1.AgentMessage_PullTransferResult{PullTransferResult: result},
	})
}
