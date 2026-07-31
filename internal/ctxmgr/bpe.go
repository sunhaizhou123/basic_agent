package ctxmgr

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// ---------------------------------------------------------------------------
// HuggingFace tokenizer.json 数据结构
// ---------------------------------------------------------------------------

type tokenizerJSON struct {
	Version      string           `json:"version"`
	Model        tokenizerModel   `json:"model"`
	AddedTokens  []tokenizerAdded `json:"added_tokens"`
	PreTokenizer *tokenizerPreTok `json:"pre_tokenizer"`
}

type tokenizerModel struct {
	Type              string         `json:"type"`
	Vocab             map[string]int `json:"vocab"`
	Merges            []string       `json:"merges"`
	UnkToken          *string        `json:"unk_token"`
	ContinuingSubword *string        `json:"continuing_subword_prefix"`
	EndOfWordSuffix   *string        `json:"end_of_word_suffix"`
	FuseUnk           bool           `json:"fuse_unk"`
	ByteFallback      bool           `json:"byte_fallback"`
}

type tokenizerAdded struct {
	ID         int    `json:"id"`
	Content    string `json:"content"`
	SingleWord bool   `json:"single_word"`
	LStrip     bool   `json:"lstrip"`
	RStrip     bool   `json:"rstrip"`
	Normalized bool   `json:"normalized"`
	Special    bool   `json:"special"`
}

type tokenizerPreTok struct {
	Type          string                `json:"type"`
	Pretokenizers []tokenizerPreTokItem `json:"pretokenizers"`
}

type tokenizerPreTokItem struct {
	Type     string            `json:"type"`
	Pattern  map[string]string `json:"pattern"`
	Behavior string            `json:"behavior"`
	Invert   bool              `json:"invert"`
}

// ---------------------------------------------------------------------------
// BPE 合并对
// ---------------------------------------------------------------------------

// mergePair 表示 BPE 合并规则中的一对符号
type mergePair struct {
	Left  string
	Right string
}

// ---------------------------------------------------------------------------
// BpeTokenizer 纯 Go 实现的 BPE 分词器
// 加载 HuggingFace tokenizer.json 格式，支持 DeepSeek V3 / LLaMA 系
// ---------------------------------------------------------------------------

type BpeTokenizer struct {
	vocab     map[string]int      // token string → id
	mergeRank map[mergePair]int   // 合并对 → 优先级（越小越优先）
	cache     map[string][]string // BPE 结果缓存
	mu        sync.RWMutex        // 保护 cache

	// GPT-2 字节编码表
	byteEncoder map[byte]rune // byte → unicode char
	byteDecoder map[rune]byte // unicode char → byte

	// 预分词正则
	reDigits *regexp.Regexp // \p{N}{1,3}
	reCJK    *regexp.Regexp // CJK 字符
	reWords  *regexp.Regexp // GPT-2 风格分词

	// 特殊 token 集合（编码时跳过）
	specialTokens map[string]bool
}

// LoadBpeTokenizer 从 HuggingFace tokenizer.json 文件加载 BPE 分词器
func LoadBpeTokenizer(path string) (*BpeTokenizer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open tokenizer.json: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read tokenizer.json: %w", err)
	}

	var tj tokenizerJSON
	if err := json.Unmarshal(data, &tj); err != nil {
		return nil, fmt.Errorf("parse tokenizer.json: %w", err)
	}

	if tj.Model.Type != "BPE" {
		return nil, fmt.Errorf("unsupported model type: %s (only BPE is supported)", tj.Model.Type)
	}

	t := &BpeTokenizer{
		vocab:         tj.Model.Vocab,
		mergeRank:     make(map[mergePair]int, len(tj.Model.Merges)),
		cache:         make(map[string][]string),
		byteEncoder:   gpt2ByteEncoder(),
		byteDecoder:   make(map[rune]byte, 256),
		specialTokens: make(map[string]bool),
	}

	// 构建 byte 解码表
	for b, r := range t.byteEncoder {
		t.byteDecoder[r] = b
	}

	// 构建合并优先级
	for i, m := range tj.Model.Merges {
		parts := strings.SplitN(m, " ", 2)
		if len(parts) != 2 {
			continue
		}
		t.mergeRank[mergePair{Left: parts[0], Right: parts[1]}] = i
	}

	// 收集特殊 token
	for _, at := range tj.AddedTokens {
		if at.Special {
			t.specialTokens[at.Content] = true
		}
	}

	// 编译预分词正则
	t.reDigits = regexp.MustCompile(`\p{N}{1,3}`)
	t.reCJK = regexp.MustCompile(`[\x{4e00}-\x{9fff}\x{3040}-\x{309f}\x{30a0}-\x{30ff}\x{ac00}-\x{d7af}]+`)
	// GPT-2 风格分词正则（匹配词、标点、空白）
	// 注意：Go regexp 不支持 (?!...) 前瞻，将 \s+(?!\S) 替换为 \s+
	// 这会导致尾部空白被更积极地匹配，但对 token 计数影响极小
	t.reWords = regexp.MustCompile(
		`[!"#$%&'()*+,\-./:;<=>?@\[\\\]^_` + "`" + `{|}~][A-Za-z]+` +
			`|[^\r\n\p{L}\p{P}\p{S}]?[\p{L}\p{M}]+` +
			`| ?[\p{P}\p{S}]+[\r\n]*` +
			`|\s*[\r\n]+` +
			`|\s+`)

	return t, nil
}

// CountTokens 计算文本的 token 数量
func (t *BpeTokenizer) CountTokens(text string) int {
	if text == "" {
		return 0
	}
	tokens := t.Encode(text)
	return len(tokens)
}

// Encode 将文本编码为 token ID 列表
func (t *BpeTokenizer) Encode(text string) []int {
	if text == "" {
		return nil
	}

	// 预分词
	words := t.preTokenize(text)

	var result []int
	for _, word := range words {
		// 跳过空串
		if word == "" {
			continue
		}

		// 检查是否为特殊 token
		if t.specialTokens[word] {
			if id, ok := t.vocab[word]; ok {
				result = append(result, id)
			}
			continue
		}

		// 字节级编码
		encoded := t.byteEncodeWord(word)

		// BPE 合并
		bpeTokens := t.bpe(encoded)

		// 查找 token ID
		for _, tok := range bpeTokens {
			if id, ok := t.vocab[tok]; ok {
				result = append(result, id)
			}
		}
	}

	return result
}

// preTokenize 按预分词规则拆分文本
// 模拟 DeepSeek V3 的 Sequence 预分词器:
//  1. Split \p{N}{1,3}       — 数字按 1-3 位分组
//  2. Split CJK+              — 中日韩字符独立
//  3. Split GPT-2 风格        — 英文词、标点、空白
func (t *BpeTokenizer) preTokenize(text string) []string {
	if text == "" {
		return nil
	}

	// 第一步：用三个正则交替匹配
	// 按 offset 排序取非重叠匹配
	type match struct {
		start, end int
		text       string
	}

	var matches []match

	// 数字 1-3 位
	for _, m := range t.reDigits.FindAllStringIndex(text, -1) {
		matches = append(matches, match{m[0], m[1], text[m[0]:m[1]]})
	}
	// CJK 字符组
	for _, m := range t.reCJK.FindAllStringIndex(text, -1) {
		matches = append(matches, match{m[0], m[1], text[m[0]:m[1]]})
	}
	// GPT-2 风格词/标点/空白
	for _, m := range t.reWords.FindAllStringIndex(text, -1) {
		matches = append(matches, match{m[0], m[1], text[m[0]:m[1]]})
	}

	// 按 start 排序，同 start 取最长
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].start != matches[j].start {
			return matches[i].start < matches[j].start
		}
		return matches[i].end > matches[j].end
	})

	// 去重叠：贪心取最长非重叠匹配
	var selected []match
	lastEnd := 0
	for _, m := range matches {
		if m.start >= lastEnd {
			selected = append(selected, m)
			lastEnd = m.end
		}
	}

	// 如果没有匹配到任何内容，将整个文本作为单个词
	if len(selected) == 0 {
		return []string{text}
	}

	// 补充未匹配的文本片段（两个 match 之间的间隙）
	var result []string
	prevEnd := 0
	for _, m := range selected {
		if m.start > prevEnd {
			// 间隙文本也作为词
			result = append(result, text[prevEnd:m.start])
		}
		result = append(result, m.text)
		prevEnd = m.end
	}
	// 尾部
	if prevEnd < len(text) {
		result = append(result, text[prevEnd:])
	}

	return result
}

// byteEncodeWord 将文本词转换为 GPT-2 字节级 unicode 表示
// 每个 byte → 对应的 rune（GPT-2 字节编码表）
func (t *BpeTokenizer) byteEncodeWord(word string) []string {
	runes := []rune(word)
	result := make([]string, 0, len(runes)+1)

	for _, r := range runes {
		// 逐 rune 处理：将其 UTF-8 字节逐一映射到 GPT-2 字符
		buf := make([]byte, 4)
		n := utf8EncodeRune(buf, r)
		for j := range n {
			encoded, ok := t.byteEncoder[buf[j]]
			if ok {
				result = append(result, string(encoded))
			}
			// 如果 byte 不在编码表中（理论上不会发生），跳过
		}
	}

	return result
}

// bpe 对符号序列执行 BPE 合并
func (t *BpeTokenizer) bpe(symbols []string) []string {
	if len(symbols) <= 1 {
		return symbols
	}

	// 查缓存
	key := strings.Join(symbols, "\x00")
	t.mu.RLock()
	if cached, ok := t.cache[key]; ok {
		t.mu.RUnlock()
		return cached
	}
	t.mu.RUnlock()

	// 迭代合并
	for {
		// 找到优先级最高（rank 最小）的相邻对
		bestPair := mergePair{}
		bestRank := -1

		for i := 0; i < len(symbols)-1; i++ {
			pair := mergePair{Left: symbols[i], Right: symbols[i+1]}
			rank, ok := t.mergeRank[pair]
			if ok && (bestRank == -1 || rank < bestRank) {
				bestRank = rank
				bestPair = pair
			}
		}

		// 没有可合并的对
		if bestRank == -1 {
			break
		}

		// 执行合并
		merged := bestPair.Left + bestPair.Right
		newSymbols := make([]string, 0, len(symbols))
		i := 0
		for i < len(symbols) {
			if i < len(symbols)-1 && symbols[i] == bestPair.Left && symbols[i+1] == bestPair.Right {
				newSymbols = append(newSymbols, merged)
				i += 2
			} else {
				newSymbols = append(newSymbols, symbols[i])
				i++
			}
		}
		symbols = newSymbols

		if len(symbols) <= 1 {
			break
		}
	}

	// 写缓存
	t.mu.Lock()
	t.cache[key] = symbols
	t.mu.Unlock()

	return symbols
}

// ---------------------------------------------------------------------------
// GPT-2 字节编码表
// ---------------------------------------------------------------------------

// gpt2ByteEncoder 生成 GPT-2 的 byte→unicode 映射
// 可打印 ASCII (33-126)、Latin-1 可打印 (161-172, 174-255) 保持原值
// 其余 byte 映射到 U+0100 开始的 Unicode 字符
func gpt2ByteEncoder() map[byte]rune {
	// 可直接映射的 byte 范围
	printable := make(map[byte]bool)
	for b := range byte(33) - 1 + 94 { // 33..126
		printable[33+b] = true
	}
	for b := range byte(161) - 1 + 12 { // 161..172
		printable[161+b] = true
	}
	for b := range byte(174) - 1 + 82 { // 174..255
		printable[174+b] = true
	}

	encoder := make(map[byte]rune, 256)
	n := rune(0)
	for b := range 256 {
		if printable[byte(b)] {
			encoder[byte(b)] = rune(b)
		} else {
			encoder[byte(b)] = rune(256) + n
			n++
		}
	}
	return encoder
}

// utf8EncodeRune 手动将 rune 编码为 UTF-8 字节（避免 import unicode/utf8 开销）
func utf8EncodeRune(buf []byte, r rune) int {
	switch {
	case r <= 0x7F:
		buf[0] = byte(r)
		return 1
	case r <= 0x7FF:
		buf[0] = byte(0xC0 | (r >> 6))
		buf[1] = byte(0x80 | (r & 0x3F))
		return 2
	case r <= 0xFFFF:
		buf[0] = byte(0xE0 | (r >> 12))
		buf[1] = byte(0x80 | ((r >> 6) & 0x3F))
		buf[2] = byte(0x80 | (r & 0x3F))
		return 3
	default:
		buf[0] = byte(0xF0 | (r >> 18))
		buf[1] = byte(0x80 | ((r >> 12) & 0x3F))
		buf[2] = byte(0x80 | ((r >> 6) & 0x3F))
		buf[3] = byte(0x80 | (r & 0x3F))
		return 4
	}
}
