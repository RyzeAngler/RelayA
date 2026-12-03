// Package localapi defines the JSON-RPC contract between Desktop, suxuan-mcp, and suxuan-hub.
package localapi

import "encoding/json"

// Version is the local API protocol version.
const Version = "2"

// Request is one newline-delimited JSON-RPC request.
type Request struct {
	ProtocolVersion string          `json:"protocol_version,omitempty"`
	Caller          Caller          `json:"caller,omitempty"`
	JSONRPC         string          `json:"jsonrpc"`
	ID              string          `json:"id"`
	Method          string          `json:"method"`
	Params          json.RawMessage `json:"params,omitempty"`
}

// Response is one newline-delimited JSON-RPC response.
type Response struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id"`
	Result  any    `json:"result,omitempty"`
	Error   *Error `json:"error,omitempty"`
}

// Error is a machine-readable JSON-RPC application error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Event is a server-to-client local API notification.
type Event struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// NewRequest creates a versioned local API request.
func NewRequest(id, method string, params any) (Request, error) {
	encoded, err := json.Marshal(params)
	if err != nil {
		return Request{}, err
	}
	return Request{ProtocolVersion: Version, JSONRPC: "2.0", ID: id, Method: method, Params: encoded}, nil
}
