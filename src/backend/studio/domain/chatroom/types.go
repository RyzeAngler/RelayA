package chatroom

// GitDiff is read-only repository evidence. Its status paths and diff are
// project-wide and do not attribute another writer's changes to one agent.
type GitDiff struct {
	IsGitRepo bool     `json:"is_git_repo"`
	Branch    string   `json:"branch"`
	Status    []string `json:"status,omitempty"`
	Stat      string   `json:"stat,omitempty"`
	Diff      string   `json:"diff"`
	Truncated bool     `json:"truncated,omitempty"`
}
