package auth

import "context"

// userIDKey 是用户 ID 在请求上下文中的键。
type userIDKey struct{}

// WithUserID 把鉴权通过的用户 ID 注入 ctx。
func WithUserID(ctx context.Context, userID int64) context.Context {
	return context.WithValue(ctx, userIDKey{}, userID)
}

// UserIDFromContext 读取当前请求的用户 ID；未鉴权返回 0。
func UserIDFromContext(ctx context.Context) int64 {
	if v, ok := ctx.Value(userIDKey{}).(int64); ok {
		return v
	}
	return 0
}
