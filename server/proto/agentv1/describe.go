package agentv1

import "strings"

// Describe names a master command for the log and says whether it is routine.
// Routine commands (reads, polling, keystrokes' neighbours) are logged at
// debug level; everything else is an action and is logged at info level.
// Terminal input is never logged, so it has no name.
func (m *MasterMessage) Describe() (kind string, routine bool) {
	switch payload := m.GetPayload().(type) {
	case *MasterMessage_RunJob:
		return "run_job", false
	case *MasterMessage_Cancel:
		return "cancel_job", false
	case *MasterMessage_FileRequest:
		op := payload.FileRequest.GetOp()
		name := "file_" + strings.ToLower(strings.TrimPrefix(op.String(), "FILE_OP_"))
		return name, op == FileOp_FILE_OP_LIST || op == FileOp_FILE_OP_STAT || op == FileOp_FILE_OP_READ
	case *MasterMessage_FileTransfer:
		return "file_transfer", false
	case *MasterMessage_ServeTransfer:
		if payload.ServeTransfer.GetStop() {
			return "serve_transfer_stop", false
		}
		return "serve_transfer", false
	case *MasterMessage_PullTransfer:
		return "pull_transfer", false
	case *MasterMessage_HostTool:
		request := payload.HostTool
		return "host_tool_" + request.GetKind() + "_" + request.GetOp(), request.GetOp() == "list"
	case *MasterMessage_TerminalOpen:
		return "terminal_open", false
	case *MasterMessage_TerminalClose:
		return "terminal_close", false
	case *MasterMessage_Shutdown:
		return "shutdown", false
	case *MasterMessage_PolicyUpdate:
		return "policy_update", false
	case *MasterMessage_ProcessRequest:
		return "processes", true
	case *MasterMessage_CheckRequest:
		return "check", true
	case *MasterMessage_TerminalList:
		return "terminal_list", true
	case *MasterMessage_TerminalResize:
		return "terminal_resize", true
	case *MasterMessage_TerminalDetach:
		return "terminal_detach", true
	case *MasterMessage_StatsStream:
		return "stats_stream", true
	case *MasterMessage_JobAck:
		return "job_ack", true
	case *MasterMessage_RegisterResponse:
		return "register_response", true
	default:
		return "", true
	}
}
