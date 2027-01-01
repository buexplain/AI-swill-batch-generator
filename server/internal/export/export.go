// Package export 将故事导出为 Markdown 文件（data/exports）。
package export

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/story"
)

// Service 导出服务。
type Service struct {
	db  *zcdb.DBDao
	dir string
}

// NewService 构造；dir 为导出目录（相对工作目录）。
func NewService(db *zcdb.DBDao, dir string) *Service {
	return &Service{db: db, dir: dir}
}

// Export 导出故事为 Markdown，返回文件名。
func (s *Service) Export(ctx context.Context, st *story.StoryRow) (string, error) {
	var b strings.Builder

	b.WriteString("# " + st.Title + "\n\n")
	if st.Genre != "" {
		b.WriteString("> 题材：" + st.Genre + "\n\n")
	}
	if st.StyleGuide != "" {
		b.WriteString("> 文风：" + st.StyleGuide + "\n\n")
	}

	// 设定库。
	var docs []struct {
		Name    string `db:"name"`
		Content string `db:"content"`
	}
	if err := s.db.Builder().Table("bible_docs").
		Where("story_id", "=", st.ID).
		OrderBy("id", "ASC").
		Find(ctx, &docs); err == nil && len(docs) > 0 {
		b.WriteString("## 设定库\n\n")
		for _, d := range docs {
			b.WriteString("### " + docTitle(d.Name) + "\n\n" + strings.TrimSpace(d.Content) + "\n\n")
		}
	}

	// 章节。
	var chapters []struct {
		Num        int     `db:"num"`
		Title      string  `db:"title"`
		Status     string  `db:"status"`
		Draft      *string `db:"draft"`
		Transcript *string `db:"transcript"`
	}
	if err := s.db.Builder().Table("chapters").
		Where("story_id", "=", st.ID).
		OrderBy("num", "ASC").
		Find(ctx, &chapters); err != nil {
		return "", fmt.Errorf("export: 章节查询失败: %w", err)
	}
	if len(chapters) > 0 {
		b.WriteString("## 正文\n\n")
	}
	for _, ch := range chapters {
		b.WriteString(fmt.Sprintf("### 第 %d 章 %s\n\n", ch.Num, ch.Title))
		switch {
		case ch.Draft != nil && *ch.Draft != "":
			b.WriteString(strings.TrimSpace(*ch.Draft) + "\n\n")
		case ch.Transcript != nil && *ch.Transcript != "":
			b.WriteString("（本章尚未成文，以下为演绎流水）\n\n```json\n" + *ch.Transcript + "\n```\n\n")
		default:
			b.WriteString("（本章尚未演绎）\n\n")
		}
	}

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", fmt.Errorf("export: 创建导出目录失败: %w", err)
	}
	name := fmt.Sprintf("story-%d-%s.md", st.ID, time.Now().Format("20060102-150405"))
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("export: 写出文件失败: %w", err)
	}
	return name, nil
}

// Open 读取导出文件（name 已由路由层做过白名单校验）。
func (s *Service) Open(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.dir, name))
}

// docTitle 设定文档名转标题。
func docTitle(name string) string {
	switch name {
	case "world":
		return "世界观"
	case "power-system":
		return "力量体系"
	case "factions":
		return "势力格局"
	case "volume-1":
		return "第一卷 卷纲"
	}
	return name
}
