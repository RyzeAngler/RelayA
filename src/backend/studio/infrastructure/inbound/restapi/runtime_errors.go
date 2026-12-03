package restapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *Server) runtimeError(w http.ResponseWriter, err error) {
	status, code, message := http.StatusInternalServerError, 10005, "Studio operation failed"
	switch {
	case errors.Is(err, application.ErrHostRequired):
		status, code, message = http.StatusConflict, 10012, err.Error()
	case errors.Is(err, agentruntime.ErrBackgroundServiceNotFound), errors.Is(err, chatroom.ErrNotFound):
		status, code, message = http.StatusNotFound, 10006, err.Error()
	case errors.Is(err, chatroom.ErrAgentBusyInChat), errors.Is(err, chatroom.ErrAgentAttachedTUI), errors.Is(err, chatroom.ErrSessionUnbound):
		status, code, message = http.StatusConflict, 10007, err.Error()
	case errors.Is(err, agentruntime.ErrBackgroundServiceConflict), errors.Is(err, agentruntime.ErrProcessIdentityChanged), errors.Is(err, chatroom.ErrConflict), errors.Is(err, chatroom.ErrAgentBusy), errors.Is(err, chatroom.ErrRolloverConflict):
		status, code, message = http.StatusConflict, 10007, err.Error()
	case errors.Is(err, agentruntime.ErrInvalidBackgroundService), errors.Is(err, chatroom.ErrInvalidArgument), errors.Is(err, application.ErrInvalidAgentConfiguration):
		status, code, message = http.StatusBadRequest, 10001, err.Error()
	case errors.Is(err, agentruntime.ErrProcessConfirmationRequired):
		status, code, message = http.StatusForbidden, 10003, err.Error()
	case errors.Is(err, chatroom.ErrSummaryFailed), errors.Is(err, application.ErrHostPlanning):
		status, code, message = http.StatusBadGateway, 10009, err.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		status, code, message = http.StatusRequestTimeout, 10008, "Studio operation cancelled or timed out"
	default:
		s.config.Logger.Error("studio operation failed", "error", err)
	}
	s.writeJSON(w, status, code, message, nil)
}
