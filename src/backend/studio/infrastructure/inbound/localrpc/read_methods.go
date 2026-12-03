package localrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type projectInput struct {
	ProjectID string `json:"project_id"`
}
type messagesInput struct {
	RoomID   string `json:"room_id"`
	AfterSeq int64  `json:"after_seq"`
}

func (s *Server) readMethod(ctx context.Context, request localapi.Request) (any, *localapi.Error) {
	if s.reader == nil {
		return nil, &localapi.Error{Code: "UNAVAILABLE", Message: "studio read-only services are not configured"}
	}
	var result any
	var err error
	switch request.Method {
	case "studio.read_consensus", "studio.read_git_diff":
		var input projectInput
		err = decodeReadParams(request.Params, &input)
		if err == nil {
			err = validateReadID(input.ProjectID)
		}
		if err != nil {
			return nil, &localapi.Error{Code: "INVALID_PARAMS", Message: err.Error()}
		}
		if request.Method == "studio.read_consensus" {
			result, err = s.reader.ReadConsensus(ctx, input.ProjectID)
		} else {
			result, err = s.reader.ReadGitDiff(ctx, input.ProjectID)
		}
	case "studio.read_messages":
		var input messagesInput
		err = decodeReadParams(request.Params, &input)
		if err == nil {
			err = validateReadID(input.RoomID)
		}
		if err == nil && input.AfterSeq < 0 {
			err = errors.New("after_seq must be nonnegative")
		}
		if err != nil {
			return nil, &localapi.Error{Code: "INVALID_PARAMS", Message: err.Error()}
		}
		result, err = s.reader.ReadMessages(ctx, input.RoomID, input.AfterSeq)
	default:
		return nil, &localapi.Error{Code: "METHOD_NOT_FOUND", Message: "unknown studio method"}
	}
	if err != nil {
		code := "BACKEND_ERROR"
		if errors.Is(err, chatroom.ErrNotFound) {
			code = "NOT_FOUND"
		}
		return nil, &localapi.Error{Code: code, Message: err.Error()}
	}
	return result, nil
}
func decodeReadParams(raw json.RawMessage, target any) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("read parameters must be an object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid read parameters: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("read parameters contain trailing data")
	}
	return nil
}
func validateReadID(id string) error {
	if id == "" || strings.TrimSpace(id) != id || len(id) > 200 || strings.ContainsAny(id, "\x00\r\n") {
		return errors.New("a nonempty resource ID is required")
	}
	return nil
}
