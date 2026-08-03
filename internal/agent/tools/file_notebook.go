package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// NotebookEditParams Jupyter Notebook 编辑参数
type NotebookEditParams struct {
	FilePath  string `json:"file_path" jsonschema:"description=Jupyter notebook 文件路径"`
	CellID    string `json:"cell_id" jsonschema:"description=单元格 ID"`
	NewSource string `json:"new_source" jsonschema:"description=新的单元格内容"`
	CellType  string `json:"cell_type,omitempty" jsonschema:"description=单元格类型: code/markdown"`
	EditMode  string `json:"edit_mode,omitempty" jsonschema:"description=操作: replace/insert/delete"`
}

// NotebookTool 编辑 Jupyter Notebook 单元格
// 错误以字符串返回（error=nil），让 LLM 收到反馈可调整策略，避免 agent 崩溃
func NotebookTool(ctx context.Context, p NotebookEditParams) (string, error) {
	fp, err := safePath(ctx, p.FilePath)
	if err != nil {
		return fmt.Sprintf("路径校验失败: %s", err.Error()), nil
	}

	data, err := os.ReadFile(fp)
	if err != nil {
		return fmt.Sprintf("无法读取 notebook %s: %s", fp, err.Error()), nil
	}

	var nb map[string]any
	if err := json.Unmarshal(data, &nb); err != nil {
		return fmt.Sprintf("无效的 notebook 格式: %s", err.Error()), nil
	}

	cells, ok := nb["cells"].([]any)
	if !ok {
		return "notebook 缺少 cells 字段", nil
	}

	editMode := p.EditMode
	if editMode == "" {
		editMode = "replace"
	}

	switch editMode {
	case "replace":
		idx := findCellIndex(cells, p.CellID)
		if idx < 0 {
			return fmt.Sprintf("未找到单元格 %s", p.CellID), nil
		}
		cell, ok := cells[idx].(map[string]any)
		if !ok {
			return "无效的单元格格式", nil
		}
		cell["source"] = p.NewSource
		if p.CellType != "" {
			cell["cell_type"] = p.CellType
		}

	case "insert":
		cellType := p.CellType
		if cellType == "" {
			cellType = "code"
		}
		newCell := map[string]any{
			"cell_type": cellType,
			"source":    p.NewSource,
			"metadata":  map[string]any{},
			"id":        p.CellID,
		}
		if cellType == "code" {
			newCell["outputs"] = []any{}
			newCell["execution_count"] = nil
		}
		// Insert after the cell with matching CellID; if empty/not found, append at end
		insertIdx := len(cells)
		if p.CellID != "" {
			idx := findCellIndex(cells, p.CellID)
			if idx >= 0 {
				insertIdx = idx + 1
			}
		}
		cells = append(cells[:insertIdx], append([]any{newCell}, cells[insertIdx:]...)...)
		nb["cells"] = cells

	case "delete":
		idx := findCellIndex(cells, p.CellID)
		if idx < 0 {
			return fmt.Sprintf("未找到单元格 %s", p.CellID), nil
		}
		nb["cells"] = append(cells[:idx], cells[idx+1:]...)

	default:
		return fmt.Sprintf("不支持的操作: %s（支持 replace/insert/delete）", editMode), nil
	}

	out, err := json.MarshalIndent(nb, "", "  ")
	if err != nil {
		return fmt.Sprintf("序列化 notebook 失败: %s", err.Error()), nil
	}

	// 确保 .ipynb 文件以换行结尾
	if !strings.HasSuffix(string(out), "\n") {
		out = append(out, '\n')
	}

	// 原子写入：先写临时文件再 rename，防止写入过程中崩溃损坏 notebook 文件
	tmp := fp + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return fmt.Sprintf("写入 notebook 失败: %s", err.Error()), nil
	}
	if err := os.Rename(tmp, fp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Sprintf("写入 notebook 失败（重命名）: %s", err.Error()), nil
	}

	return fmt.Sprintf("Notebook %s 已更新（操作: %s）", fp, editMode), nil
}

// findCellIndex 在 cells 数组中查找指定 ID 的单元格索引
func findCellIndex(cells []any, cellID string) int {
	for i, c := range cells {
		cell, ok := c.(map[string]any)
		if !ok {
			continue
		}
		id, _ := cell["id"].(string)
		if id == cellID {
			return i
		}
	}
	return -1
}
