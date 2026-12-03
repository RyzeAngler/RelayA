package application

import (
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// Validate every addressed member before changing the room or committing a submission.
func (o *RoomOrchestrator) validateRecipientsAvailable(agents []chatroom.RoomAgent) error {
	var unavailable []string
	for _, agent := range agents {
		if _, err := o.config.Drivers.Lookup(agent.AgentType); err != nil {
			unavailable = append(unavailable, fmt.Sprintf("%s (%v)", agent.DisplayName, err))
		}
	}
	if len(unavailable) > 0 {
		return fmt.Errorf("%w: 以下成员当前不可用，请重新扫描或改选接收者：%s", chatroom.ErrInvalidArgument, strings.Join(unavailable, "、"))
	}
	return nil
}
