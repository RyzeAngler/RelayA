package lan

import "context"

func (m *Manager) reportSessionError(ctx context.Context, err error) {
	if cancelled := ctx.Err(); cancelled != nil && onlyContextError(err, cancelled) {
		return
	}
	m.reportError(err)
}

// A repository error joined with cancellation must remain visible. Ignore only
// wrappers and joins whose leaves all equal this operation's cancellation.
func onlyContextError(err, cancelled error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !onlyContextError(cause, cancelled) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return onlyContextError(wrapped.Unwrap(), cancelled)
	}
	return err == cancelled
}
