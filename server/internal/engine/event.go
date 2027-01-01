// Package engine 实现演绎引擎：轮转演绎、checkpoint、实时流水广播。
package engine

import (
	"encoding/json"
	"sync"
)

// Event 推送给前端的演绎事件（对应方案 5.5 WS 协议）。
type Event struct {
	Type    string `json:"type"` // round_start/agent_turn_start/agent_delta/agent_turn_end/verdict/round_end/chapter_done/paused/error
	Round   int    `json:"round,omitempty"`
	Beat    int    `json:"beat,omitempty"`
	Agent   string `json:"agent,omitempty"`
	TurnID  string `json:"turn_id,omitempty"`
	Delta   string `json:"delta,omitempty"`
	Content string `json:"content,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// Hub 按章节广播演绎事件。演示形态单实例，无持久化订阅。
type Hub struct {
	mu   sync.RWMutex
	subs map[int64]map[int]chan []byte
	next int
}

// NewHub 构造。
func NewHub() *Hub {
	return &Hub{subs: make(map[int64]map[int]chan []byte)}
}

// Subscribe 订阅某章节的事件流；返回取消函数。
func (h *Hub) Subscribe(chapterID int64) (<-chan []byte, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[chapterID] == nil {
		h.subs[chapterID] = make(map[int]chan []byte)
	}
	h.next++
	id := h.next
	ch := make(chan []byte, 256)
	h.subs[chapterID][id] = ch
	unsubscribe := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if m, ok := h.subs[chapterID]; ok {
			if c, ok := m[id]; ok {
				close(c)
				delete(m, id)
			}
		}
	}
	return ch, unsubscribe
}

// Broadcast 向订阅了该章节的所有连接推送事件。
func (h *Hub) Broadcast(chapterID int64, ev Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, ch := range h.subs[chapterID] {
		select {
		case ch <- data:
		default: // 慢消费者直接丢帧，不阻塞演绎
		}
	}
}
