package master

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/httpapi"
)

// Tower-level endpoints: master info, live settings, and on-demand
// maintenance. Device and fleet endpoints live in fleet_handlers.go.

func (f *fleetHandlers) handleTowerInfo(w http.ResponseWriter, r *http.Request) {
	httpapi.SuccessWithMessage(w, f.towerInfo())
}

func (f *fleetHandlers) handleUpdateTowerSettings(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[towerSettingsPatch](w, r, 64<<10)
	if !ok {
		return
	}
	// Refuse a list that would lock out the browser making this change: the
	// next write from the same page would be rejected with no way back.
	if req.AllowedOrigins != nil && !httpapi.OriginAllowed(r, cleanOrigins(*req.AllowedOrigins)) {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.SettingInvalid,
			fmt.Sprintf("allowed_origins would block this browser (origin %q); add it to the list", r.Header.Get("Origin")))
		return
	}
	if err := f.updateConfig(req); err != nil {
		if errors.Is(err, errSettingPinned) {
			httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.SettingPinned, err.Error())
			return
		}
		if errors.Is(err, errInvalidSetting) {
			httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.SettingInvalid, err.Error())
			return
		}
		httpapi.InternalError(w, "failed to save settings", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, f.towerInfo())
}

func (f *fleetHandlers) handleRunMaintenance(w http.ResponseWriter, r *http.Request) {
	ranAt, err := f.runMaint()
	if err != nil {
		httpapi.InternalError(w, "maintenance failed", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{
		"last_maintenance_at": ranAt,
	})
}
