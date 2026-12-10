package master

import (
	"net/http"
	"strings"

	"github.com/ss497254/gloski/internal/httpapi"
)

// Host tools use the device's own CLI, reached over the existing agent stream.

func (d *deviceHandlers) handleListUserServices(w http.ResponseWriter, r *http.Request) {
	d.listHostTools(w, r, "user-service")
}

func (d *deviceHandlers) handleListContainers(w http.ResponseWriter, r *http.Request) {
	d.listHostTools(w, r, "container")
}

func (d *deviceHandlers) handleUserServiceAction(w http.ResponseWriter, r *http.Request) {
	d.hostToolAction(w, r, "user-service")
}

func (d *deviceHandlers) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	d.hostToolAction(w, r, "container")
}

func (d *deviceHandlers) handleUserServiceLogs(w http.ResponseWriter, r *http.Request) {
	d.hostToolLogs(w, r, "user-service")
}

func (d *deviceHandlers) handleContainerLogs(w http.ResponseWriter, r *http.Request) {
	d.hostToolLogs(w, r, "container")
}

func (d *deviceHandlers) hostToolLogs(w http.ResponseWriter, r *http.Request, kind string) {
	raw, err := d.agentService.HostTool(r.Context(), r.PathValue("id"), kind, "logs", r.PathValue("name"))
	if err != nil {
		d.writeDeviceError(w, r.PathValue("id"), err)
		return
	}
	httpapi.SuccessWithMessage(w, raw)
}

func (d *deviceHandlers) listHostTools(w http.ResponseWriter, r *http.Request, kind string) {
	raw, err := d.agentService.HostTool(r.Context(), r.PathValue("id"), kind, "list", "")
	if err != nil {
		d.writeDeviceError(w, r.PathValue("id"), err)
		return
	}
	httpapi.SuccessWithMessage(w, raw)
}

func (d *deviceHandlers) hostToolAction(w http.ResponseWriter, r *http.Request, kind string) {
	op := strings.ToLower(strings.TrimSpace(r.PathValue("op")))
	if op != "start" && op != "stop" && op != "restart" {
		httpapi.BadRequest(w, "operation must be start, stop or restart")
		return
	}
	raw, err := d.agentService.HostTool(r.Context(), r.PathValue("id"), kind, op, r.PathValue("name"))
	if err != nil {
		d.writeDeviceError(w, r.PathValue("id"), err)
		return
	}
	httpapi.SuccessWithMessage(w, raw)
}
