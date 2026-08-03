package handler

import (
	"encoding/base64"
	"fmt"
	"io"
	"strings"
)

// FilePayload 文件载荷（base64 内联，支持图片和文档）
type FilePayload struct {
	MIMEType string `json:"mime_type"`
	Data     string `json:"data"`
	Name     string `json:"name"`
}

const (
	maxAttachmentCount  = 5
	maxAttachmentBytes  = 10 * 1024 * 1024
	maxAttachmentsTotal = 20 * 1024 * 1024
)

// 文件类型分类
const (
	fileTypeImage = "image"
	fileTypePDF   = "pdf"
	fileTypeDOCX  = "docx"
)

// classifyFile 根据 MIME 类型分类文件
func classifyFile(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return fileTypeImage
	case mime == "application/pdf":
		return fileTypePDF
	case mime == "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return fileTypeDOCX
	default:
		return ""
	}
}

func validateFilePayloads(files []FilePayload) error {
	if len(files) > maxAttachmentCount {
		return fmt.Errorf("附件数量超过限制")
	}
	total := int64(0)
	for index, file := range files {
		if classifyFile(file.MIMEType) == "" {
			return fmt.Errorf("附件 %d 类型不受支持", index+1)
		}
		if len(file.Name) > 255 {
			return fmt.Errorf("附件 %d 名称过长", index+1)
		}
		decoder := base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(file.Data))
		decodedBytes, err := io.Copy(io.Discard, io.LimitReader(decoder, maxAttachmentBytes+1))
		if err != nil {
			return fmt.Errorf("附件 %d 编码无效", index+1)
		}
		if decodedBytes > maxAttachmentBytes {
			return fmt.Errorf("附件 %d 超过大小限制", index+1)
		}
		total += decodedBytes
		if total > maxAttachmentsTotal {
			return fmt.Errorf("附件总大小超过限制")
		}
	}
	return nil
}
