package chatroom

type CanvasNode struct {
	ID         string        `json:"id"`
	Execution  string        `json:"execution"`
	MemberID   string        `json:"member_id"`
	Title      string        `json:"title"`
	Status     NodeStatus    `json:"status"`
	Inputs     []string      `json:"inputs"`
	Deliveries []DeliveryRef `json:"deliveries"`
	Received   bool          `json:"received"`
}
type CanvasEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Path string `json:"path"`
}
type Canvas struct {
	SessionID string           `json:"session_id"`
	Revisions map[string]int64 `json:"revisions"`
	Nodes     []CanvasNode     `json:"nodes"`
	Edges     []CanvasEdge     `json:"edges"`
}
