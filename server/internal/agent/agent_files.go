package agent

import (
	"context"
	"encoding/json"

	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/proto/agentv1"
)

// statFile describes a file without reading it.
func (rt *Runtime) statFile(path string) (*agentv1.FileResult, error) {
	_, info, err := rt.files.GetFileInfo(path)
	if err != nil {
		return nil, err
	}
	return &agentv1.FileResult{Size: info.Size(), ModTimeUnix: info.ModTime().Unix(), IsDir: info.IsDir()}, nil
}

// fileErrorCode marks a FileResult as a failure reported by the device.
const fileErrorCode = 1

// fileError wraps an operation error for the master.
func fileError(err error) *agentv1.FileResult {
	return &agentv1.FileResult{Code: fileErrorCode, Message: err.Error()}
}

// handleFile runs one file request from the master and sends its result back
// on the stream.
func (rt *Runtime) handleFile(ctx context.Context, id string, request *agentv1.FileRequest) {
	result := &agentv1.FileResult{}
	switch request.GetOp() {
	case agentv1.FileOp_FILE_OP_LIST:
		listing, err := rt.files.List(request.GetPath())
		if err != nil {
			result = fileError(err)
			break
		}
		raw, err := json.Marshal(listing)
		if err != nil {
			result = fileError(err)
			break
		}
		result.EntriesJson = string(raw)
	case agentv1.FileOp_FILE_OP_READ:
		content, err := rt.files.Read(request.GetPath(), request.GetForceText())
		if err != nil {
			result = fileError(err)
			break
		}
		result.Content = []byte(content)
	case agentv1.FileOp_FILE_OP_WRITE:
		if err := rt.files.Write(request.GetPath(), string(request.GetContent())); err != nil {
			result = fileError(err)
		}
	case agentv1.FileOp_FILE_OP_DELETE:
		if err := rt.files.Delete(request.GetPath()); err != nil {
			result = fileError(err)
		}
	case agentv1.FileOp_FILE_OP_MKDIR:
		mkdir := rt.files.Mkdir
		if request.GetMeta() != nil {
			mkdir = rt.files.MkdirCopy
		}
		if err := mkdir(request.GetPath()); err != nil {
			result = fileError(err)
		}
	case agentv1.FileOp_FILE_OP_RENAME:
		if err := rt.files.Rename(request.GetPath(), request.GetNewPath()); err != nil {
			result = fileError(err)
		}
	case agentv1.FileOp_FILE_OP_COPY, agentv1.FileOp_FILE_OP_MOVE:
		operation := rt.files.Copy
		if request.GetOp() == agentv1.FileOp_FILE_OP_MOVE {
			operation = rt.files.Move
		}
		copied, err := operation(request.GetPath(), request.GetNewPath(), request.GetConflict())
		if err != nil {
			result = fileError(err)
			break
		}
		result.Skipped = copied.Skipped
		result.Target = files.ToTildePath(copied.Target)
		result.Size = copied.Bytes
	case agentv1.FileOp_FILE_OP_SYMLINK:
		if err := rt.files.SymlinkCopy(request.GetPath(), request.GetNewPath()); err != nil {
			result = fileError(err)
		}
	case agentv1.FileOp_FILE_OP_SET_META:
		mode, modTime := fileMeta(request.GetMeta())
		if err := rt.files.SetMetaCopy(request.GetPath(), mode, modTime); err != nil {
			result = fileError(err)
		}
	case agentv1.FileOp_FILE_OP_STAT:
		stat, err := rt.statFile(request.GetPath())
		if err != nil {
			result = fileError(err)
			break
		}
		result = stat
	default:
		result.Code, result.Message = fileErrorCode, "unsupported file operation"
	}
	if result.GetCode() != 0 {
		logCommandFailure(ctx, "file", id, request.GetPath()+": "+result.GetMessage())
	}
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload:   &agentv1.AgentMessage_FileResult{FileResult: result},
	})
}
