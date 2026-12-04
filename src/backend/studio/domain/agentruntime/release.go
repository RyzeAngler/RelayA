package agentruntime

// ReleaseComparison compares the scanned executable with its publisher's release channel.
type ReleaseComparison struct {
	Status    string `json:"status"`
	Installed string `json:"installed"`
	Latest    string `json:"latest,omitempty"`
	Source    string `json:"source,omitempty"`
}
