package restapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/task"
)

type Code int

const (
	CodeOK Code = 0

	CodeInvalidArgument      Code = 10001
	CodeInvalidJSON          Code = 10002
	CodeUnauthenticated      Code = 10003
	CodeForbidden            Code = 10004
	CodeResourceNotFound     Code = 10005
	CodeMethodNotAllowed     Code = 10006
	CodeUnsupportedMediaType Code = 10007
	CodeRevisionConflict     Code = 10008
	CodeIdempotencyConflict  Code = 10009
	CodeRateLimited          Code = 10010
	CodeInternalError        Code = 10011
	CodeServiceUnavailable   Code = 10012
	CodeOperationTimeout     Code = 10013

	CodeTaskInvalidState        Code = 20001
	CodeTaskNotRecipient        Code = 20002
	CodeTaskAlreadyDecided      Code = 20003
	CodeTaskFilesUnavailable    Code = 20004
	CodeAgentNotFound           Code = 30001
	CodeAgentOffline            Code = 30002
	CodeAgentBusy               Code = 30003
	CodeAgentNotLocal           Code = 30004
	CodeAgentDetectionFailed    Code = 30005
	CodeAgentUnavailable        Code = 30006
	CodeMemberNotFound          Code = 40001
	CodeMemberOffline           Code = 40002
	CodeMemberCannotReceive     Code = 40003
	CodeSettingsInvalid         Code = 50001
	CodeSettingsPathUnavailable Code = 50002
	CodeAvatarInvalid           Code = 50003
	CodeMediaNotFound           Code = 60001
	CodeMediaNotReady           Code = 60002
	CodeMediaIntegrity          Code = 60003
	CodeArtifactNotReady        Code = 60004
	CodeArtifactIntegrity       Code = 60005
	CodeEventCursorExpired      Code = 70001
)

type FieldError struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type Envelope struct {
	Code      Code         `json:"code"`
	Message   string       `json:"message"`
	Data      any          `json:"data"`
	Details   []FieldError `json:"details,omitempty"`
	RequestID string       `json:"request_id"`
}

type APIError struct {
	Code       Code
	HTTPStatus int
	Message    string
	Details    []FieldError
}

func (e *APIError) Error() string { return e.Message }

func encodeEnvelope(envelope Envelope) ([]byte, error) {
	return json.Marshal(envelope)
}

func writeEnvelope(w http.ResponseWriter, status int, envelope Envelope) {
	encoded, err := encodeEnvelope(envelope)
	if err != nil {
		status = http.StatusInternalServerError
		encoded = []byte(`{"code":10011,"message":"encode response failed","data":null,"request_id":"unknown"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}

func successEnvelope(requestID string, data any) Envelope {
	return Envelope{Code: CodeOK, Message: "OK", Data: data, RequestID: requestID}
}

func failureEnvelope(requestID string, value *APIError) Envelope {
	return Envelope{Code: value.Code, Message: value.Message, Data: nil, Details: value.Details, RequestID: requestID}
}

func mapError(err error) *APIError {
	if err == nil {
		return nil
	}
	var apiError *APIError
	if errors.As(err, &apiError) {
		return apiError
	}
	switch {
	case errors.Is(err, application.ErrInvalidArgument):
		return &APIError{Code: CodeInvalidArgument, HTTPStatus: http.StatusBadRequest, Message: "invalid request parameter"}
	case errors.Is(err, application.ErrConnectionUnavailable):
		return &APIError{Code: CodeServiceUnavailable, HTTPStatus: http.StatusServiceUnavailable, Message: "LAN connection service is unavailable"}
	case errors.Is(err, application.ErrRevisionConflict):
		return &APIError{Code: CodeRevisionConflict, HTTPStatus: http.StatusPreconditionFailed, Message: "resource revision does not match If-Match"}
	case errors.Is(err, application.ErrIdempotencyConflict):
		return &APIError{Code: CodeIdempotencyConflict, HTTPStatus: http.StatusConflict, Message: "idempotency key was already used for another request"}
	case errors.Is(err, application.ErrIdempotencyInProgress):
		return &APIError{Code: CodeServiceUnavailable, HTTPStatus: http.StatusServiceUnavailable, Message: "idempotency request is still in progress"}
	case errors.Is(err, application.ErrTaskNotRecipient):
		return &APIError{Code: CodeTaskNotRecipient, HTTPStatus: http.StatusForbidden, Message: "current user is not the task recipient"}
	case errors.Is(err, application.ErrTaskAlreadyDecided):
		return &APIError{Code: CodeTaskAlreadyDecided, HTTPStatus: http.StatusConflict, Message: "task was already accepted or rejected"}
	case errors.Is(err, application.ErrTaskFilesUnavailable):
		return &APIError{Code: CodeTaskFilesUnavailable, HTTPStatus: http.StatusConflict, Message: "task input files are unavailable"}
	case errors.Is(err, application.ErrExecutionAlreadyStarted), errors.Is(err, task.ErrInvalidTransition), errors.Is(err, task.ErrInvalidAssignment):
		return &APIError{Code: CodeTaskInvalidState, HTTPStatus: http.StatusConflict, Message: "task state does not allow this update"}
	case errors.Is(err, application.ErrAgentNotFound):
		return &APIError{Code: CodeAgentNotFound, HTTPStatus: http.StatusNotFound, Message: "agent not found"}
	case errors.Is(err, application.ErrAgentOffline):
		return &APIError{Code: CodeAgentOffline, HTTPStatus: http.StatusConflict, Message: "agent is offline"}
	case errors.Is(err, application.ErrAgentBusy):
		return &APIError{Code: CodeAgentBusy, HTTPStatus: http.StatusConflict, Message: "agent is busy"}
	case errors.Is(err, application.ErrAgentUnavailable):
		return &APIError{Code: CodeAgentUnavailable, HTTPStatus: http.StatusConflict, Message: "agent is unavailable"}
	case errors.Is(err, application.ErrAgentNotLocal):
		return &APIError{Code: CodeAgentNotLocal, HTTPStatus: http.StatusConflict, Message: "agent does not belong to the local device"}
	case errors.Is(err, application.ErrAgentDetectionUnavailable):
		return &APIError{Code: CodeAgentDetectionFailed, HTTPStatus: http.StatusInternalServerError, Message: "agent detection is unavailable"}
	case errors.Is(err, application.ErrSettingsPathInvalid):
		return &APIError{Code: CodeSettingsPathUnavailable, HTTPStatus: http.StatusUnprocessableEntity, Message: "settings directory is unavailable"}
	case errors.Is(err, application.ErrSettingsInvalid):
		return &APIError{Code: CodeSettingsInvalid, HTTPStatus: http.StatusUnprocessableEntity, Message: "settings are invalid"}
	case errors.Is(err, application.ErrAvatarInvalid):
		return &APIError{Code: CodeAvatarInvalid, HTTPStatus: http.StatusUnprocessableEntity, Message: "avatar is invalid"}
	case errors.Is(err, application.ErrMediaIntegrity):
		return &APIError{Code: CodeMediaIntegrity, HTTPStatus: http.StatusInternalServerError, Message: "media integrity check failed"}
	case errors.Is(err, application.ErrArtifactNotReady):
		return &APIError{Code: CodeArtifactNotReady, HTTPStatus: http.StatusConflict, Message: "artifact is not ready"}
	case errors.Is(err, application.ErrArtifactIntegrity):
		return &APIError{Code: CodeArtifactIntegrity, HTTPStatus: http.StatusInternalServerError, Message: "artifact integrity check failed"}
	case errors.Is(err, application.ErrForbidden):
		return &APIError{Code: CodeForbidden, HTTPStatus: http.StatusForbidden, Message: "resource access is forbidden"}
	case errors.Is(err, application.ErrNotFound):
		return &APIError{Code: CodeResourceNotFound, HTTPStatus: http.StatusNotFound, Message: "resource not found"}
	default:
		return &APIError{Code: CodeInternalError, HTTPStatus: http.StatusInternalServerError, Message: "internal server error"}
	}
}
