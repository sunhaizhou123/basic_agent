package handler

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/ledongthuc/pdf"
)

const (
	maxExtractedDocumentBytes = 5 * 1024 * 1024
	maxPDFPages               = 500
)

// extractTextFromPDF 从 base64 编码的 PDF 数据中提取文本
func extractTextFromPDF(base64Data string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return "", fmt.Errorf("PDF base64 解码失败: %w", err)
	}

	reader, err := pdf.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("PDF 解析失败: %w", err)
	}

	var buf strings.Builder
	pageCount := reader.NumPage()
	if pageCount > maxPDFPages {
		return "", fmt.Errorf("PDF 页数超过限制")
	}
	for i := 1; i <= pageCount; i++ {
		page := reader.Page(i)
		if page.V.IsNull() {
			continue
		}
		text, err := page.GetPlainText(nil)
		if err != nil {
			continue
		}
		buf.WriteString(text)
		if buf.Len() > maxExtractedDocumentBytes {
			return "", fmt.Errorf("PDF 解压文本超过大小限制")
		}
		if i < pageCount {
			buf.WriteString("\n\n")
		}
	}
	return buf.String(), nil
}

// extractTextFromDOCX 从 base64 编码的 DOCX 数据中提取文本
// DOCX 本质是 ZIP 包，文本在 word/document.xml 中的 <w:t> 标签内
func extractTextFromDOCX(base64Data string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return "", fmt.Errorf("DOCX base64 解码失败: %w", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("DOCX 解压失败: %w", err)
	}

	// 找到 word/document.xml
	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", fmt.Errorf("DOCX 中未找到 word/document.xml")
	}

	rc, err := docFile.Open()
	if err != nil {
		return "", fmt.Errorf("DOCX 读取 document.xml 失败: %w", err)
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, maxExtractedDocumentBytes+1))
	if err != nil {
		return "", fmt.Errorf("DOCX 读取内容失败: %w", err)
	}
	if len(data) > maxExtractedDocumentBytes {
		return "", fmt.Errorf("DOCX 解压内容超过大小限制")
	}

	return extractDOCXText(data), nil
}

// docxDocument 解析 word/document.xml 所需的最小结构
type docxDocument struct {
	XMLName xml.Name `xml:"document"`
	Body    docxBody `xml:"body"`
}

type docxBody struct {
	Paragraphs []docxParagraph `xml:"p"`
}

type docxParagraph struct {
	Runs []docxRun `xml:"r"`
}

type docxRun struct {
	Text docxText `xml:"t"`
}

type docxText struct {
	Content string `xml:",chardata"`
	Space   string `xml:"space,attr"`
}

// extractDOCXText 从 document.xml 字节中提取纯文本
func extractDOCXText(data []byte) string {
	var doc docxDocument
	if err := xml.Unmarshal(data, &doc); err != nil {
		// 降级：用正则提取 <w:t> 标签内容
		return extractDOCXTextFallback(data)
	}

	var paragraphs []string
	for _, p := range doc.Body.Paragraphs {
		var runs []string
		for _, r := range p.Runs {
			if r.Text.Content != "" {
				runs = append(runs, r.Text.Content)
			}
		}
		if len(runs) > 0 {
			paragraphs = append(paragraphs, strings.Join(runs, ""))
		}
	}
	return strings.Join(paragraphs, "\n")
}

// extractDOCXTextFallback 正则降级提取
func extractDOCXTextFallback(data []byte) string {
	var texts []string
	content := string(data)
	// 简单匹配 <w:t> 或 <w:t xml:space="preserve"> 中的文本
	for _, match := range extractBetween(content, "<w:t", "</w:t>") {
		// 去掉标签属性部分，只取 > 后的内容
		idx := strings.Index(match, ">")
		if idx >= 0 && idx+1 < len(match) {
			texts = append(texts, match[idx+1:])
		}
	}
	return strings.Join(texts, "")
}

// extractBetween 提取 startTag 和 endTag 之间的内容（含 startTag）
func extractBetween(content, startTag, endTag string) []string {
	var results []string
	for {
		idx := strings.Index(content, startTag)
		if idx == -1 {
			break
		}
		endIdx := strings.Index(content[idx:], endTag)
		if endIdx == -1 {
			break
		}
		results = append(results, content[idx:idx+endIdx+len(endTag)])
		content = content[idx+endIdx+len(endTag):]
	}
	return results
}
