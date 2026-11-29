package master

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/master/agentstream"
)

// runJobRequest is the plain, one-off command form. Script runs and service
// restarts go through their own endpoints, which apply params, timeouts, stop
// commands and exclusive checks. Accepting script_id or run_kind here would let
// a caller skip all of them.
type runJobRequest struct {
	Command      string `json:"command"`
	CWD          string `json:"cwd"`
	Detach       bool   `json:"detach"`
	StopCommand  string `json:"stop_command"`
	OnDisconnect string `json:"on_disconnect"`
}

func (d *deviceHandlers) handleListJobs(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	jobs, err := d.agentService.ListJobs(deviceID)
	if err != nil {
		d.writeDeviceError(w, deviceID, err)
		return
	}
	httpapi.Success(w, map[string]interface{}{"jobs": jobs})
}

func (d *deviceHandlers) handleRunJob(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeJSON[runJobRequest](w, r, 1<<20)
	if !ok {
		return
	}
	if strings.TrimSpace(request.Command) == "" {
		httpapi.BadRequest(w, "command is required")
		return
	}
	deviceID := r.PathValue("id")
	var (
		job *jobs.Job
		err error
	)
	if request.Detach || request.StopCommand != "" || request.OnDisconnect != "" {
		job, err = d.agentService.RunJobWithOptions(r.Context(), deviceID, request.Command, request.CWD, agentstream.JobRunOptions{
			Detach:       request.Detach,
			StopCommand:  request.StopCommand,
			OnDisconnect: request.OnDisconnect,
		})
	} else {
		job, err = d.agentService.RunJob(r.Context(), deviceID, request.Command, request.CWD)
	}
	if err != nil {
		d.writeDeviceError(w, deviceID, err)
		return
	}
	httpapi.Success(w, job)
}

// deviceJob loads the job named in the URL and checks that it belongs to the
// device in the same URL, so one device's path cannot reach another's jobs.
func (d *deviceHandlers) deviceJob(w http.ResponseWriter, r *http.Request) (*jobs.Job, bool) {
	deviceID := r.PathValue("id")
	job, err := d.agentService.GetJob(r.PathValue("jobId"))
	if err != nil {
		d.writeDeviceError(w, deviceID, err)
		return nil, false
	}
	if job.DeviceID != deviceID {
		httpapi.NotFound(w, "job not found")
		return nil, false
	}
	return job, true
}

func (d *deviceHandlers) handleGetJob(w http.ResponseWriter, r *http.Request) {
	if job, ok := d.deviceJob(w, r); ok {
		httpapi.Success(w, job)
	}
}

func (d *deviceHandlers) handleJobLogs(w http.ResponseWriter, r *http.Request) {
	job, ok := d.deviceJob(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode == "" {
		mode = "tail"
	}
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := d.agentService.JobLogPage(job.ID, mode, offset, limit)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	httpapi.Success(w, page)
}

func (d *deviceHandlers) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	job, ok := d.deviceJob(w, r)
	if !ok {
		return
	}
	if err := d.agentService.CancelJob(r.Context(), job.DeviceID, job.ID, "cancelled by user"); err != nil {
		writeAgentError(w, err)
		return
	}
	httpapi.SuccessWithMessage(w, nil)
}

func (d *deviceHandlers) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	job, ok := d.deviceJob(w, r)
	if !ok {
		return
	}
	if err := d.agentService.DeleteJob(job.ID); err != nil {
		writeAgentError(w, err)
		return
	}
	httpapi.SuccessWithMessage(w, nil)
}
