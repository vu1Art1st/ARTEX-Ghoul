package intercept

import "context"

// TargetScope is what an approval/coalescing key is bound to: one task or one
// conversation. Adapted from BaaRai/ARTEX@95c5cea intercept/intercept.go.
type TargetScope struct {
	TaskID         string
	ConversationID int64
	Enabled        func() bool
}

type targetScopeCtxKey struct{}

func WithTargetScope(ctx context.Context, s TargetScope) context.Context {
	return context.WithValue(ctx, targetScopeCtxKey{}, s)
}

func TargetScopeFromContext(ctx context.Context) (s TargetScope, ok bool) {
	s, ok = ctx.Value(targetScopeCtxKey{}).(TargetScope)
	return
}
