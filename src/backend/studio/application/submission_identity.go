package application

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func directMessageIdentity(roomID string, request PostMessageRequest) (string, string, error) {
	if request.ClientSubmissionID == "" {
		return uuid.NewString(), "", nil
	}
	var id, digest string
	if len(request.ClientSubmissionID) > 128 {
		return "", "", fmt.Errorf("%w: submission id too long", chatroom.ErrInvalidArgument)
	}
	id = uuid.NewSHA1(uuid.NameSpaceURL, []byte(roomID+"\x00"+request.ClientSubmissionID)).String()
	// The same logical set of recipients can be serialized in different orders.
	targets := slices.Clone(request.AgentIDs)
	slices.Sort(targets)
	request.AgentIDs = slices.Compact(targets)
	if len(request.AgentIDs) == 0 || request.MentionAll {
		request.AgentIDs = nil
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return "", "", err
	}
	digest = fmt.Sprintf("%x", sha256.Sum256(payload))
	return id, digest, nil
}
