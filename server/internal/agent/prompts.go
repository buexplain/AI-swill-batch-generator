// Package agent 加载 prompt 模板（prompts/*.yaml）并装配各智能体的调用。
package agent

import (
	"embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed all:templates
var promptFS embed.FS

// Template 单个智能体的 prompt 模板。
type Template struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
	System  string `yaml:"system"`
}

// Registry 模板注册表，启动时一次性加载。
type Registry struct {
	templates map[string]Template
}

// LoadTemplates 从嵌入的 templates/ 目录加载全部 *.yaml。
func LoadTemplates() (*Registry, error) {
	entries, err := promptFS.ReadDir("templates")
	if err != nil {
		return nil, fmt.Errorf("agent: 读取模板目录失败: %w", err)
	}
	reg := &Registry{templates: make(map[string]Template)}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		data, err := promptFS.ReadFile("templates/" + e.Name())
		if err != nil {
			return nil, fmt.Errorf("agent: 读取 %s 失败: %w", e.Name(), err)
		}
		var t Template
		if err := yaml.Unmarshal(data, &t); err != nil {
			return nil, fmt.Errorf("agent: 解析 %s 失败: %w", e.Name(), err)
		}
		name := strings.TrimSuffix(e.Name(), ".yaml")
		if t.Name == "" {
			t.Name = name
		}
		reg.templates[name] = t
	}
	if len(reg.templates) == 0 {
		return nil, fmt.Errorf("agent: 未加载到任何模板")
	}
	return reg, nil
}

// Get 取模板；不存在时报错。
func (r *Registry) Get(name string) (Template, error) {
	t, ok := r.templates[name]
	if !ok {
		return Template{}, fmt.Errorf("agent: 模板 %s 不存在", name)
	}
	return t, nil
}

// Render 把变量代入模板文本：{{key}} 占位符。
func Render(text string, vars map[string]string) string {
	for k, v := range vars {
		text = strings.ReplaceAll(text, "{{"+k+"}}", v)
	}
	return text
}
