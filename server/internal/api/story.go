// story.go 故事/章节/演绎控制/导出的 HTTP 处理器。
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/buexplain/zckg/zchttp"

	"story/internal/auth"
	"story/internal/engine"
	"story/internal/story"
)

var exportFileRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// idParam 路径参数 {id}。
type idParam struct {
	ID int64 `json:"id"`
}

// fileParam 路径参数 {file}。
type fileParam struct {
	File string `json:"file"`
}

// registerStoryRoutes 注册业务路由（NewRouter 中 Stories 就绪时调用）。
func registerStoryRoutes(r *zchttp.Router, d Deps) {
	sg := r.Group("/stories", d.Auth.Middleware())
	sg.POST("", createStory(d))
	sg.GET("", listStories(d))
	sg.GET("/{id}", getStory(d))
	sg.GET("/{id}/chapters", listChapters(d))
	sg.GET("/{id}/bible", getBible(d))
	sg.POST("/{id}/export", exportStory(d))
	sg.POST("/{id}/chapters/draft-next", draftNextChapter(d))

	ch := r.Group("/chapters", d.Auth.Middleware())
	ch.GET("/{id}/materials", getMaterials(d))
	ch.PATCH("/{id}/materials", patchMaterials(d))
	ch.GET("/{id}/transcript", getTranscript(d))
	ch.GET("/{id}/draft", getDraft(d))
	ch.PATCH("/{id}/draft", patchDraft(d))
	ch.POST("/{id}/finalize", finalizeChapter(d))
	ch.GET("/{id}/versions", listVersions(d))
	ch.POST("/{id}/rollback", rollbackChapter(d))
	ch.POST("/{id}/simulate/start", simStart(d))
	ch.POST("/{id}/simulate/pause", simPause(d))
	ch.POST("/{id}/simulate/stop", simStop(d))
	ch.POST("/{id}/simulate/resume", simResume(d))
	// WS 不走 auth 中间件（浏览器无法自定义请求头），由处理器校验 ?token=<JWT>。
	r.GET("/chapters/{id}/simulate/stream", simStream(d))

	r.GET("/exports/{file}", downloadExport(d))
}

// ---- 请求/响应结构 ----

type createStoryReq struct {
	Title       string                 `json:"title" nonzero:"true"`
	Genre       string                 `json:"genre"`
	StyleGuide  string                 `json:"style_guide"`
	BibleInput  string                 `json:"bible_input"`
	Protagonist story.CharacterInput   `json:"protagonist"`
	Supporting  []story.CharacterInput `json:"supporting"`
}

type createStoryRes struct {
	ID int64 `json:"id"`
}

type storyItem struct {
	ID             int64  `json:"id"`
	Title          string `json:"title"`
	Genre          string `json:"genre"`
	StyleGuide     string `json:"style_guide"`
	Status         string `json:"status"`
	Mode           string `json:"mode"`
	CurrentChapter int    `json:"current_chapter"`
}

type listStoriesRes struct {
	Items []storyItem `json:"items"`
}

type getStoryRes struct {
	Story    storyItem           `json:"story"`
	Chapters []story.ChapterView `json:"chapters"`
}

type listChaptersRes struct {
	Items []story.ChapterView `json:"items"`
}

type bibleRes struct {
	Items []story.BibleDoc `json:"items"`
}

type materialsRes struct {
	Status    string           `json:"status"`
	Title     string           `json:"title"`
	Materials *story.Materials `json:"materials"`
}

type patchMaterialsReq struct {
	ID             int64                   `json:"id"`
	ChapterTitle   *string                 `json:"chapter_title"`
	Goal           *string                 `json:"goal"`
	Tone           *string                 `json:"tone"`
	Beats          []string                `json:"beats"`
	SceneOverrides map[string]*story.Scene `json:"scene_overrides"`
	Intent         map[string]string       `json:"intent"`
	KnowsAdd       map[string][]string     `json:"knows_add"`
	MustNotKnowAdd map[string][]string     `json:"must_not_know_add"`
}

type transcriptRes struct {
	Content string `json:"content"`
}

type patchDraftReq struct {
	ID      int64  `json:"id"`
	Content string `json:"content" nonzero:"true"`
}

type draftRes struct {
	Content string `json:"content"`
}

type finalizeRes struct {
	Status string `json:"status"`
}

type listVersionsRes struct {
	Items []story.ArchiveVersion `json:"items"`
}

type rollbackReq struct {
	ID      int64 `json:"id"`
	Version int   `json:"version" nonzero:"true"`
}

type rollbackRes struct {
	Status string `json:"status"`
}

type simActionRes struct {
	Started bool   `json:"started"`
	Status  string `json:"status"`
}

type exportRes struct {
	File string `json:"file"`
}

// ---- 故事 ----

func createStory(d Deps) func(context.Context, createStoryReq) (createStoryRes, error) {
	return func(ctx context.Context, req createStoryReq) (createStoryRes, error) {
		userID := auth.UserIDFromContext(ctx)
		if strings.TrimSpace(req.Title) == "" {
			return createStoryRes{}, NewStatusError(http.StatusBadRequest, "书名不能为空", nil)
		}
		if strings.TrimSpace(req.Protagonist.Name) == "" {
			return createStoryRes{}, NewStatusError(http.StatusBadRequest, "主角设定不能为空", nil)
		}
		// 预检密钥可用性：没有密钥时立即报错，避免创建半截故事。
		resolved, err := d.LLM.ClientFor(ctx, userID)
		if err != nil {
			return createStoryRes{}, NewStatusError(http.StatusBadRequest, "尚未配置可用的大模型密钥，请先在设置中添加", err)
		}
		input := story.CreateReq{
			Title: req.Title, Genre: req.Genre, StyleGuide: req.StyleGuide,
			BibleInput: req.BibleInput, Protagonist: req.Protagonist, Supporting: req.Supporting,
		}
		id, err := d.Stories.Create(ctx, userID, input)
		if err != nil {
			return createStoryRes{}, err
		}
		// 初始化流水线异步执行：world-builder → outline-planner → 第 1 章材料。
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			if err := d.Stories.InitPipeline(bg, resolved.Client, resolved.Models, userID, id, input); err != nil {
				_ = d.Stories.SetStoryStatus(bg, id, "init_failed")
				slog.Default().Error("故事初始化流水线失败", "err", err, "story_id", id)
			}
		}()
		return createStoryRes{ID: id}, nil
	}
}

func listStories(d Deps) func(context.Context, struct{}) (listStoriesRes, error) {
	return func(ctx context.Context, _ struct{}) (listStoriesRes, error) {
		rows, err := d.Stories.List(ctx, auth.UserIDFromContext(ctx))
		if err != nil {
			return listStoriesRes{}, err
		}
		items := make([]storyItem, 0, len(rows))
		for _, r := range rows {
			items = append(items, toStoryItem(r))
		}
		return listStoriesRes{Items: items}, nil
	}
}

func getStory(d Deps) func(context.Context, idParam) (getStoryRes, error) {
	return func(ctx context.Context, req idParam) (getStoryRes, error) {
		userID := auth.UserIDFromContext(ctx)
		row, err := d.Stories.Get(ctx, userID, req.ID)
		if err != nil {
			return getStoryRes{}, statusFromNotFound(err)
		}
		chs, err := d.Stories.ListChapters(ctx, userID, req.ID)
		if err != nil {
			return getStoryRes{}, err
		}
		return getStoryRes{Story: toStoryItem(*row), Chapters: chs}, nil
	}
}

func listChapters(d Deps) func(context.Context, idParam) (listChaptersRes, error) {
	return func(ctx context.Context, req idParam) (listChaptersRes, error) {
		rows, err := d.Stories.ListChapters(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return listChaptersRes{}, statusFromNotFound(err)
		}
		return listChaptersRes{Items: rows}, nil
	}
}

func getBible(d Deps) func(context.Context, idParam) (bibleRes, error) {
	return func(ctx context.Context, req idParam) (bibleRes, error) {
		rows, err := d.Stories.Bible(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return bibleRes{}, statusFromNotFound(err)
		}
		return bibleRes{Items: rows}, nil
	}
}

func toStoryItem(r story.StoryRow) storyItem {
	return storyItem{
		ID: r.ID, Title: r.Title, Genre: r.Genre, StyleGuide: r.StyleGuide,
		Status: r.Status, Mode: r.Mode, CurrentChapter: r.CurrentChapter,
	}
}

// ---- 材料 ----

func getMaterials(d Deps) func(context.Context, idParam) (materialsRes, error) {
	return func(ctx context.Context, req idParam) (materialsRes, error) {
		mats, row, err := d.Stories.GetMaterials(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return materialsRes{}, statusFromNotFound(err)
		}
		return materialsRes{Status: row.Status, Title: row.Title, Materials: mats}, nil
	}
}

func patchMaterials(d Deps) func(context.Context, patchMaterialsReq) (materialsRes, error) {
	return func(ctx context.Context, req patchMaterialsReq) (materialsRes, error) {
		mats, err := d.Stories.PatchMaterials(ctx, auth.UserIDFromContext(ctx), req.ID, story.PatchMaterialsReq{
			ChapterTitle:   req.ChapterTitle,
			Goal:           req.Goal,
			Tone:           req.Tone,
			Beats:          req.Beats,
			SceneOverrides: req.SceneOverrides,
			Intent:         req.Intent,
			KnowsAdd:       req.KnowsAdd,
			MustNotKnowAdd: req.MustNotKnowAdd,
		})
		if err != nil {
			return materialsRes{}, statusFromNotFound(err)
		}
		return materialsRes{Status: story.StatusMaterialReady, Materials: mats}, nil
	}
}

// ---- 流水/正文 ----

func getTranscript(d Deps) func(context.Context, idParam) (transcriptRes, error) {
	return func(ctx context.Context, req idParam) (transcriptRes, error) {
		content, err := d.Stories.GetTranscript(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return transcriptRes{}, statusFromNotFound(err)
		}
		return transcriptRes{Content: content}, nil
	}
}

func getDraft(d Deps) func(context.Context, idParam) (draftRes, error) {
	return func(ctx context.Context, req idParam) (draftRes, error) {
		content, err := d.Stories.GetDraft(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return draftRes{}, statusFromNotFound(err)
		}
		return draftRes{Content: content}, nil
	}
}

func patchDraft(d Deps) func(context.Context, patchDraftReq) (draftRes, error) {
	return func(ctx context.Context, req patchDraftReq) (draftRes, error) {
		if err := d.Stories.PatchDraft(ctx, auth.UserIDFromContext(ctx), req.ID, req.Content); err != nil {
			return draftRes{}, statusFromNotFound(err)
		}
		return draftRes{Content: req.Content}, nil
	}
}

func finalizeChapter(d Deps) func(context.Context, idParam) (finalizeRes, error) {
	return func(ctx context.Context, req idParam) (finalizeRes, error) {
		userID := auth.UserIDFromContext(ctx)
		status, err := d.Stories.Finalize(ctx, userID, req.ID)
		if err != nil {
			return finalizeRes{}, statusFromNotFound(err)
		}
		// 定稿后自动起草下一章（异步，导演读取卷纲/大事记/流水账装配材料）。
		go autoDraftNext(d, userID, req.ID)
		return finalizeRes{Status: status}, nil
	}
}

// chapterIDOf 定稿的章节所属故事 ID（用于自动起草）。
func autoDraftNext(d Deps, userID, chapterID int64) {
	bg, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	row, err := d.Stories.GetChapterRow(bg, chapterID)
	if err != nil {
		return
	}
	resolved, err := d.LLM.ClientFor(bg, userID)
	if err != nil {
		slog.Default().Error("自动起草下一章失败（密钥不可用）", "err", err, "story_id", row.StoryID)
		return
	}
	if _, err := d.Stories.DraftNextChapter(bg, resolved.Client, resolved.Models, userID, row.StoryID); err != nil {
		if errors.Is(err, story.ErrNextExists) {
			return
		}
		slog.Default().Error("自动起草下一章失败", "err", err, "story_id", row.StoryID)
	}
}

type draftNextRes struct {
	ChapterID int64 `json:"chapter_id"`
}

// draftNextChapter 手动触发下一章起草（重试失败残留或提前规划）。
func draftNextChapter(d Deps) func(context.Context, idParam) (draftNextRes, error) {
	return func(ctx context.Context, req idParam) (draftNextRes, error) {
		userID := auth.UserIDFromContext(ctx)
		resolved, err := d.LLM.ClientFor(ctx, userID)
		if err != nil {
			return draftNextRes{}, NewStatusError(http.StatusBadRequest, "尚未配置可用的大模型密钥，请先在设置中添加", err)
		}
		chapterID, err := d.Stories.DraftNextChapter(ctx, resolved.Client, resolved.Models, userID, req.ID)
		if errors.Is(err, story.ErrNextExists) {
			return draftNextRes{}, NewStatusError(http.StatusConflict, "下一章已存在", err)
		}
		if err != nil {
			return draftNextRes{}, statusFromNotFound(err)
		}
		return draftNextRes{ChapterID: chapterID}, nil
	}
}

func listVersions(d Deps) func(context.Context, idParam) (listVersionsRes, error) {
	return func(ctx context.Context, req idParam) (listVersionsRes, error) {
		rows, err := d.Stories.Versions(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return listVersionsRes{}, statusFromNotFound(err)
		}
		return listVersionsRes{Items: rows}, nil
	}
}

func rollbackChapter(d Deps) func(context.Context, rollbackReq) (rollbackRes, error) {
	return func(ctx context.Context, req rollbackReq) (rollbackRes, error) {
		status, err := d.Stories.Rollback(ctx, auth.UserIDFromContext(ctx), req.ID, req.Version)
		if err != nil {
			return rollbackRes{}, statusFromNotFound(err)
		}
		return rollbackRes{Status: status}, nil
	}
}

// ---- 演绎控制 ----

type simStartReq struct {
	ID     int64 `json:"id"`
	Resume bool  `json:"resume"`
}

type simIDReq struct {
	ID int64 `json:"id"`
}

func simStart(d Deps) func(context.Context, simStartReq) (simActionRes, error) {
	return func(ctx context.Context, req simStartReq) (simActionRes, error) {
		return simulate(d, ctx, req.ID, req.Resume)
	}
}

func simResume(d Deps) func(context.Context, simIDReq) (simActionRes, error) {
	return func(ctx context.Context, req simIDReq) (simActionRes, error) {
		return simulate(d, ctx, req.ID, true)
	}
}

func simulate(d Deps, ctx context.Context, chapterID int64, resume bool) (simActionRes, error) {
	userID := auth.UserIDFromContext(ctx)
	storyID, _, err := d.Stories.ChapterOwner(ctx, userID, chapterID)
	if err != nil {
		return simActionRes{}, statusFromNotFound(err)
	}
	// 引擎任务必须挂后台上下文：请求 ctx 在响应后即取消。
	if err := d.Engine.Start(context.Background(), userID, storyID, chapterID, resume); err != nil {
		if err == engine.ErrBusy {
			return simActionRes{}, NewStatusError(http.StatusConflict, "该故事已有演绎在进行中", err)
		}
		return simActionRes{}, err
	}
	return simActionRes{Started: true, Status: story.StatusSimulating}, nil
}

func simPause(d Deps) func(context.Context, simIDReq) (simActionRes, error) {
	return func(ctx context.Context, req simIDReq) (simActionRes, error) {
		d.Engine.ControlOf(req.ID).Paused.Store(true)
		return simActionRes{Started: false, Status: story.StatusPaused}, nil
	}
}

func simStop(d Deps) func(context.Context, simIDReq) (simActionRes, error) {
	return func(ctx context.Context, req simIDReq) (simActionRes, error) {
		d.Engine.ControlOf(req.ID).Stop.Store(true)
		return simActionRes{Started: false, Status: story.StatusPaused}, nil
	}
}

// ---- 导出 ----

func exportStory(d Deps) func(context.Context, idParam) (exportRes, error) {
	return func(ctx context.Context, req idParam) (exportRes, error) {
		row, err := d.Stories.Get(ctx, auth.UserIDFromContext(ctx), req.ID)
		if err != nil {
			return exportRes{}, statusFromNotFound(err)
		}
		name, err := d.Exports.Export(ctx, row)
		if err != nil {
			return exportRes{}, err
		}
		return exportRes{File: name}, nil
	}
}

func downloadExport(d Deps) func(context.Context, fileParam) (struct{}, error) {
	return func(ctx context.Context, req fileParam) (struct{}, error) {
		if !exportFileRe.MatchString(req.File) || strings.Contains(req.File, "..") {
			return struct{}{}, NewStatusError(http.StatusBadRequest, "非法文件名", nil)
		}
		data, err := d.Exports.Open(req.File)
		if err != nil {
			if os.IsNotExist(err) {
				return struct{}{}, NewStatusError(http.StatusNotFound, "导出文件不存在", err)
			}
			return struct{}{}, err
		}
		w, ok := zchttp.ResponseWriterFromContext(ctx)
		if !ok {
			return struct{}{}, NewStatusError(http.StatusInternalServerError, "响应不可用", nil)
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename="+req.File)
		_, err = w.Write(data)
		return struct{}{}, err
	}
}

// statusFromNotFound 把领域 NotFound 转为 404。
func statusFromNotFound(err error) error {
	if err == story.ErrNotFound {
		return NewStatusError(http.StatusNotFound, "资源不存在", err)
	}
	return err
}
