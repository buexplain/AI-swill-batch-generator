package engine

import (
	"context"
	"database/sql"

	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/buexplain/zckg/zcdb"
	"github.com/buexplain/zckg/zclock"

	"story/internal/agent"
	"story/internal/llm"
	"story/internal/story"
)

// Control 单章演绎的运行控制（暂停/停止旗标）。
type Control struct {
	Paused atomic.Bool
	Stop   atomic.Bool
}

// Engine 演绎引擎。单实例形态：任务直接在本进程 goroutine 执行，
// 每故事用 zclock LocalLock 互斥，checkpoint 每轮落库。
type Engine struct {
	db       *zcdb.DBDao
	registry *agent.Registry
	factory  *llm.Factory
	hub      *Hub
	lockTTL  time.Duration

	mu       sync.Mutex
	controls map[int64]*Control // chapterID → control
	locks    map[int64]zclock.Locker
}

// New 构造。
func New(db *zcdb.DBDao, registry *agent.Registry, factory *llm.Factory, hub *Hub) *Engine {
	return &Engine{
		db:       db,
		registry: registry,
		factory:  factory,
		hub:      hub,
		lockTTL:  30 * time.Second,
		controls: make(map[int64]*Control),
		locks:    make(map[int64]zclock.Locker),
	}
}

// ControlOf 取（或建）某章的运行控制。
func (e *Engine) ControlOf(chapterID int64) *Control {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c, ok := e.controls[chapterID]; ok {
		return c
	}
	c := &Control{}
	e.controls[chapterID] = c
	return c
}

// IsRunning 该章是否正在演绎。
func (e *Engine) IsRunning(chapterID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.controls[chapterID]
	return ok && !c.Stop.Load()
}

// ErrBusy 该故事已有演绎在进行。
var ErrBusy = errors.New("engine: 该故事已有演绎在进行中")

// Start 启动一次演绎（异步 goroutine）。resume=true 时从 checkpoint 续演。
func (e *Engine) Start(ctx context.Context, userID, storyID, chapterID int64, resume bool) error {
	lock, ok := e.acquireLock(storyID)
	if !ok {
		return ErrBusy
	}
	ctrl := e.ControlOf(chapterID)
	ctrl.Paused.Store(false)
	ctrl.Stop.Store(false)

	go func() {
		// 引擎在独立 goroutine 运行：任何 panic 都不能带崩整个服务进程。
		defer func() {
			if r := recover(); r != nil {
				slogError("演绎引擎 panic", fmt.Errorf("%v", r))
				e.hub.Broadcast(chapterID, Event{Type: "error", Code: "panic", Message: fmt.Sprintf("%v", r)})
			}
		}()
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.Background(), zclock.ReleaseTimeout)
			defer cancel()
			lock.Release(releaseCtx)
			e.mu.Lock()
			delete(e.controls, chapterID)
			e.mu.Unlock()
		}()
		taskCtx, cancel := lock.Context(ctx)
		defer cancel()
		if err := e.run(taskCtx, userID, storyID, chapterID, resume, ctrl); err != nil {
			slogError("演绎异常终止", err)
			e.hub.Broadcast(chapterID, Event{Type: "error", Code: "engine", Message: err.Error()})
		}
	}()
	return nil
}

// Subscribe 暴露某章事件流的订阅入口（WS 处理器使用）。
func (e *Engine) Subscribe(chapterID int64) (<-chan []byte, func()) {
	return e.hub.Subscribe(chapterID)
}

// acquireLock 获取故事级租约锁（进程内 LocalLock，M1 单实例）。
func (e *Engine) acquireLock(storyID int64) (zclock.Locker, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	lock := zclock.NewLocalLock(fmt.Sprintf("story:%d", storyID), e.lockTTL)
	if !lock.Acquire(context.Background(), 0) {
		return nil, false
	}
	e.locks[storyID] = lock
	return lock, true
}

// loadChapter 读取章节行（materials/checkpoint）。
func (e *Engine) loadChapter(ctx context.Context, userID, storyID, chapterID int64) (ChapterRow, error) {
	var row ChapterRow
	err := e.db.Builder().Table("chapters").
		Where("id", "=", chapterID).
		Where("story_id", "=", storyID).
		First(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return row, story.ErrNotFound
	}
	return row, err
}

// ChapterRow chapters 行视图。
type ChapterRow struct {
	ID         int64   `db:"id"`
	StoryID    int64   `db:"story_id"`
	Num        int     `db:"num"`
	Title      string  `db:"title"`
	Status     string  `db:"status"`
	Materials  string  `db:"materials"`
	Transcript *string `db:"transcript"`
	Draft      *string `db:"draft"`
	Checkpoint *string `db:"checkpoint"`
}
