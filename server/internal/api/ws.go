// ws.go 演绎实时事件流（WebSocket）。
// 浏览器 WS 无法自定义请求头，鉴权走 ?token=<JWT> 查询参数。
package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/buexplain/zckg/zchttp"
	"github.com/gorilla/websocket"

	"story/internal/story"
)

// simStreamReq GET /chapters/{id}/simulate/stream?token=<JWT>。
type simStreamReq struct {
	ID    int64  `json:"id"`
	Token string `json:"token"`
}

func simStream(d Deps) func(context.Context, simStreamReq) (struct{}, error) {
	return func(ctx context.Context, req simStreamReq) (struct{}, error) {
		// 1. 鉴权：查询参数携带 JWT。
		if req.Token == "" {
			return struct{}{}, NewStatusError(http.StatusUnauthorized, "缺少访问令牌", nil)
		}
		userID, err := d.Auth.Parse(req.Token)
		if err != nil {
			return struct{}{}, NewStatusError(http.StatusUnauthorized, "访问令牌无效或已过期", err)
		}
		// 2. 归属校验。
		if _, _, err := d.Stories.ChapterOwner(ctx, userID, req.ID); err != nil {
			if errors.Is(err, story.ErrNotFound) {
				return struct{}{}, NewStatusError(http.StatusNotFound, "章节不存在", err)
			}
			return struct{}{}, err
		}
		// 3. 取原始请求/响应并升级为 WebSocket。
		r, ok := zchttp.RequestFromContext(ctx)
		w, ok2 := zchttp.ResponseWriterFromContext(ctx)
		if !ok || !ok2 {
			return struct{}{}, NewStatusError(http.StatusInternalServerError, "响应不可用", nil)
		}
		up := websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 4096,
			CheckOrigin:     func(*http.Request) bool { return true }, // 演示部署无域名，来源不限
		}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return struct{}{}, NewStatusError(http.StatusBadRequest, "WebSocket 升级失败", err)
		}
		// 4. 订阅该章事件流并泵送。
		events, unsubscribe := d.Engine.Subscribe(req.ID)
		pumpEvents(conn, events)
		unsubscribe()
		return struct{}{}, nil
	}
}

// pumpEvents 把 Hub 事件推送泵到 WS 连接；客户端断开或 Hub 关闭时返回。
func pumpEvents(conn *websocket.Conn, events <-chan []byte) {
	defer conn.Close()
	// 读泵：仅用于感知客户端断开（暂停/恢复走 REST，不消费 WS 下行数据）。
	clientClosed := make(chan struct{})
	go func() {
		defer close(clientClosed)
		conn.SetReadLimit(4096)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-clientClosed:
			return
		case data, ok := <-events:
			if !ok {
				// Hub 侧取消订阅（连接被服务端移除），正常收尾。
				_ = conn.WriteMessage(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, "stream closed"))
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		}
	}
}
