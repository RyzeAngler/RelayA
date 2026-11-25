package localapi

import "context"

// Caller contains host metadata for this call. It is outside tool arguments
// and remains local to the originating Hub.
type Caller struct {
	ClientKind string `json:"client_kind,omitempty"`
	ThreadID   string `json:"thread_id,omitempty"`
	CallID     string `json:"call_id,omitempty"`
}

type callerKey struct{}

func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

func CallerFromContext(ctx context.Context) Caller {
	value, _ := ctx.Value(callerKey{}).(Caller)
	return value
}
