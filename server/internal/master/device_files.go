package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/internal/logger"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/proto/agentv1"
)

type writeFileRequest struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type pathRequest struct {
	Path string `json:"path"`
}

type renameRequest struct {
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
}

func fileListRequest(path string) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_LIST, Path: path}
}

func fileReadRequest(path string, forceText bool) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_READ, Path: path, ForceText: forceText}
}

func fileWriteRequest(path string, content []byte) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_WRITE, Path: path, Content: content}
}

func fileDeleteRequest(path string) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_DELETE, Path: path}
}

func fileMkdirRequest(path string) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_MKDIR, Path: path}
}

func fileRenameRequest(oldPath, newPath string) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_RENAME, Path: oldPath, NewPath: newPath}
}

func fileStatRequest(path string) *agentv1.FileRequest {
	return &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_STAT, Path: path}
}

func (d *deviceHandlers) performFile(ctx context.Context, w http.ResponseWriter, deviceID string, request *agentv1.FileRequest) *agentv1.FileResult {
	result, err := d.agentService.File(ctx, deviceID, request)
	if err != nil {
		d.writeDeviceError(w, deviceID, err)
		return nil
	}
	if result.GetCode() != 0 {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.FromMessage(result.GetMessage()), result.GetMessage())
		return nil
	}
	return result
}

func (d *deviceHandlers) handleListFiles(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "~"
	}
	result := d.performFile(r.Context(), w, r.PathValue("id"), fileListRequest(path))
	if result == nil {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(result.GetEntriesJson()))
}

func (d *deviceHandlers) handleReadFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	forceText := r.URL.Query().Get("text") == "1"
	result := d.performFile(r.Context(), w, r.PathValue("id"), fileReadRequest(path, forceText))
	if result == nil {
		return
	}
	httpapi.Success(w, map[string]interface{}{"content": string(result.GetContent()), "path": path})
}

func (d *deviceHandlers) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if d.performFile(r.Context(), w, r.PathValue("id"), fileDeleteRequest(path)) != nil {
		httpapi.SuccessWithMessage(w, nil)
	}
}

func (d *deviceHandlers) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeJSON[writeFileRequest](w, r, 32<<20)
	if !ok {
		return
	}
	if d.performFile(r.Context(), w, r.PathValue("id"), fileWriteRequest(request.Path, []byte(request.Content))) != nil {
		httpapi.SuccessWithMessage(w, nil)
	}
}

func (d *deviceHandlers) handleMkdir(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeJSON[pathRequest](w, r, 1<<20)
	if !ok {
		return
	}
	if d.performFile(r.Context(), w, r.PathValue("id"), fileMkdirRequest(request.Path)) != nil {
		httpapi.SuccessWithMessage(w, nil)
	}
}

func (d *deviceHandlers) handleRename(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeJSON[renameRequest](w, r, 1<<20)
	if !ok {
		return
	}
	if d.performFile(r.Context(), w, r.PathValue("id"), fileRenameRequest(request.OldPath, request.NewPath)) != nil {
		httpapi.SuccessWithMessage(w, nil)
	}
}

// copyRequest is the body of POST /api/devices/{id}/api/files/copy. Items are
// copied or moved into Destination, keeping their names.
type copyRequest struct {
	Items       []string `json:"items"`
	Destination string   `json:"destination"`
	// Mode is "copy" (the default) or "move".
	Mode string `json:"mode"`
	// Conflict is what to do with a target that exists: "" answers 409 with
	// the conflicting names, or "overwrite", "skip", "rename".
	Conflict string `json:"conflict"`
	// SourceDevice names the device the items are on. Empty means the route's
	// device. Another device starts a background operation (202) that copies
	// between the two; see file_ops.go.
	SourceDevice string `json:"source_device,omitempty"`
}

// copyItemResult is the outcome of one item: "ok", "skipped" or "error".
type copyItemResult struct {
	Path   string `json:"path"`
	Target string `json:"target,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Code   string `json:"code,omitempty"`
	Bytes  int64  `json:"bytes"`
}

type copyResponse struct {
	Mode        string           `json:"mode"`
	Destination string           `json:"destination"`
	Results     []copyItemResult `json:"results"`
	Copied      int              `json:"copied"`
	Skipped     int              `json:"skipped"`
	Failed      int              `json:"failed"`
	Bytes       int64            `json:"bytes"`
}

const maxCopyItems = 10000

func fileCopyRequest(source, target, mode, conflict string) *agentv1.FileRequest {
	op := agentv1.FileOp_FILE_OP_COPY
	if mode == "move" {
		op = agentv1.FileOp_FILE_OP_MOVE
	}
	return &agentv1.FileRequest{Op: op, Path: source, NewPath: target, Conflict: conflict}
}

// copyPlan checks a copy request before anything is sent to the device. The
// device checks again on resolved paths; this catches the common mistakes
// with the paths as the browser wrote them.
func copyPlan(request *copyRequest, deviceID string) (string, error) {
	if request.Mode == "" {
		request.Mode = "copy"
	}
	switch {
	case request.Mode != "copy" && request.Mode != "move":
		return "", errors.New(`mode must be "copy" or "move"`)
	case request.Conflict != "" && request.Conflict != "overwrite" && request.Conflict != "skip" && request.Conflict != "rename":
		return "", errors.New(`conflict must be "", "overwrite", "skip" or "rename"`)
	case len(request.Items) == 0:
		return "", errors.New("items is empty")
	case len(request.Items) > maxCopyItems:
		return "", fmt.Errorf("at most %d items per request", maxCopyItems)
	case strings.TrimSpace(request.Destination) == "":
		return "", errors.New("destination is required")
	}
	cross := request.SourceDevice != "" && request.SourceDevice != deviceID
	destination := path.Clean(request.Destination)
	for i, item := range request.Items {
		if strings.TrimSpace(item) == "" {
			return "", errors.New("items contains an empty path")
		}
		item = path.Clean(item)
		request.Items[i] = item
		if item == "/" || item == "~" {
			return "", errcode.New(errcode.CopyIntoItself, fmt.Sprintf("cannot %s a whole root or home folder (%s)", request.Mode, item))
		}
		// On another device the same path is a different folder.
		if !cross && (destination == item || strings.HasPrefix(destination, item+"/")) {
			return "", errcode.New(errcode.CopyIntoItself, fmt.Sprintf("cannot %s %s into itself", request.Mode, item))
		}
	}
	request.Destination = destination
	return destination, nil
}

// inPlace reports whether moving item into destination would leave it where
// it is.
func inPlace(mode, item, destination string) bool {
	return mode == "move" && path.Dir(item) == destination
}

// copyConflicts lists the item names that already exist in destination, with
// one listing of the destination folder.
func (d *deviceHandlers) copyConflicts(w http.ResponseWriter, r *http.Request, deviceID string, request *copyRequest) ([]string, bool) {
	listing := d.performFile(r.Context(), w, deviceID, fileListRequest(request.Destination))
	if listing == nil {
		return nil, false
	}
	var parsed files.ListResponse
	if err := json.Unmarshal([]byte(listing.GetEntriesJson()), &parsed); err != nil {
		httpapi.InternalError(w, "destination listing", err.Error())
		return nil, false
	}
	existing := make(map[string]bool, len(parsed.Entries))
	for _, entry := range parsed.Entries {
		existing[entry.Name] = true
	}
	sameDevice := request.SourceDevice == "" || request.SourceDevice == deviceID
	conflicts := []string{}
	for _, item := range request.Items {
		name := path.Base(item)
		if !(sameDevice && inPlace(request.Mode, item, request.Destination)) && existing[name] {
			conflicts = append(conflicts, name)
		}
	}
	return conflicts, true
}

// handleCopyFiles copies or moves items into a folder on one device. One
// request per item goes to the agent, which renames when it can and copies
// (to a .gloski-part, then renamed) when it cannot. The answer lists each
// item as ok, skipped or error, so a partial failure is reported plainly.
func (d *deviceHandlers) handleCopyFiles(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	request, ok := decodeJSON[copyRequest](w, r, 4<<20)
	if !ok {
		return
	}
	destination, err := copyPlan(&request, deviceID)
	if err != nil {
		if code := errcode.Of(err); code != "" {
			httpapi.ErrorWithCode(w, http.StatusBadRequest, code, err.Error())
			return
		}
		httpapi.BadRequest(w, err.Error())
		return
	}

	cross := request.SourceDevice != "" && request.SourceDevice != deviceID
	if cross {
		// Both devices must be reachable before anything starts; an offline
		// one is a 502 with its reason, like every other file route.
		for _, id := range []string{request.SourceDevice, deviceID} {
			if !d.agentService.Connected(id) {
				d.writeDeviceError(w, id, agentstream.ErrNoAgent)
				return
			}
		}
	}

	if request.Conflict == "" {
		conflicts, ok := d.copyConflicts(w, r, deviceID, &request)
		if !ok {
			return
		}
		if len(conflicts) > 0 {
			httpapi.RecordErrorCode(w, errcode.FileExists)
			httpapi.JSON(w, http.StatusConflict, httpapi.Response{
				Success: false,
				Error:   fmt.Sprintf("%d item(s) already exist in %s", len(conflicts), destination),
				Code:    errcode.FileExists,
				Data:    map[string]any{"conflicts": conflicts},
			})
			return
		}
	}
	if cross {
		d.startFileOp(w, r, request)
		return
	}

	ctx, span := logger.StartSpan(r.Context(), "files."+request.Mode, slog.LevelInfo)
	span.Attr(logger.KeyDevice, deviceID)
	span.Attr("items", len(request.Items))
	span.Attr("destination", destination)
	span.Attr("conflict", request.Conflict)

	response := copyResponse{Mode: request.Mode, Destination: destination, Results: make([]copyItemResult, 0, len(request.Items))}
	var stopped error
	for _, item := range request.Items {
		entry := copyItemResult{Path: item}
		switch {
		case stopped != nil:
			entry.Status, entry.Error, entry.Code = "error", "not attempted: "+stopped.Error(), agentErrorCode(stopped)
		case inPlace(request.Mode, item, destination):
			entry.Status, entry.Target = "skipped", item
		default:
			result, err := d.agentService.File(ctx, deviceID, fileCopyRequest(item, path.Join(destination, path.Base(item)), request.Mode, request.Conflict))
			switch {
			case err != nil && len(response.Results) == 0:
				// The device could not be asked at all: answer like every
				// other file route (502 offline, 504 timeout).
				span.SetCode(agentErrorCode(err))
				span.End(err)
				d.writeDeviceError(w, deviceID, err)
				return
			case err != nil:
				stopped = err
				entry.Status, entry.Error, entry.Code = "error", err.Error(), agentErrorCode(err)
			case result.GetCode() != 0:
				entry.Status, entry.Error, entry.Code = "error", result.GetMessage(), errcode.FromMessage(result.GetMessage())
			case result.GetSkipped():
				entry.Status, entry.Target = "skipped", result.GetTarget()
			default:
				entry.Status, entry.Target, entry.Bytes = "ok", result.GetTarget(), result.GetSize()
			}
		}
		switch entry.Status {
		case "ok":
			response.Copied++
		case "skipped":
			response.Skipped++
		default:
			response.Failed++
		}
		response.Bytes += entry.Bytes
		response.Results = append(response.Results, entry)
	}

	span.Attr("copied", response.Copied)
	span.Attr("skipped", response.Skipped)
	span.Attr("failed", response.Failed)
	span.Attr("bytes", response.Bytes)
	var failure error
	if response.Failed > 0 {
		failure = fmt.Errorf("%d of %d item(s) failed", response.Failed, len(request.Items))
		for _, entry := range response.Results {
			if entry.Code != "" {
				span.SetCode(entry.Code)
				break
			}
		}
	}
	span.End(failure)
	httpapi.SuccessWithMessage(w, response)
}
