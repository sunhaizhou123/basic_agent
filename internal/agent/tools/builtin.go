package tools

import (
	"context"
	"fmt"
	"strings"

	"basic_agent/internal/hitl"
)

// WeatherParams 天气查询参数
type WeatherParams struct {
	City string `json:"city" jsonschema:"description=查询天气的城市"`
}

// WeatherTool 查询指定城市的天气
func WeatherTool(_ context.Context, p WeatherParams) (string, error) {
	return fmt.Sprintf("%s: 晴, 25°C, 湿度 45%%", p.City), nil
}

// CalculatorParams 计算器参数
type CalculatorParams struct {
	Expression string `json:"expression" jsonschema:"description=数学表达式，如 2+3*4"`
}

// CalculatorTool 计算数学表达式
func CalculatorTool(_ context.Context, p CalculatorParams) (string, error) {
	expr := strings.TrimSpace(p.Expression)
	// 简易安全计算：只允许数字和基本运算符
	for _, c := range expr {
		if !((c >= '0' && c <= '9') || c == '+' || c == '-' || c == '*' || c == '/' || c == '(' || c == ')' || c == ' ' || c == '.') {
			return "", fmt.Errorf("不安全的表达式: %s", expr)
		}
	}
	// 简易表达式求值（仅支持四则运算）
	result, err := evalSimple(expr)
	if err != nil {
		return "", fmt.Errorf("计算失败: %v", err)
	}
	return fmt.Sprintf("%s = %v", expr, result), nil
}

// evalSimple 简易表达式求值
func evalSimple(expr string) (float64, error) {
	// 使用递归下降解析器
	parser := &exprParser{input: expr}
	return parser.parseExpr()
}

type exprParser struct {
	input  string
	pos    int
}

func (p *exprParser) parseExpr() (float64, error) {
	return p.parseAddSub()
}

func (p *exprParser) parseAddSub() (float64, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return 0, err
	}
	for p.pos < len(p.input) {
		p.skipSpace()
		if p.pos >= len(p.input) {
			break
		}
		c := p.input[p.pos]
		if c == '+' {
			p.pos++
			right, err := p.parseMulDiv()
			if err != nil {
				return 0, err
			}
			left += right
		} else if c == '-' {
			p.pos++
			right, err := p.parseMulDiv()
			if err != nil {
				return 0, err
			}
			left -= right
		} else {
			break
		}
	}
	return left, nil
}

func (p *exprParser) parseMulDiv() (float64, error) {
	left, err := p.parseAtom()
	if err != nil {
		return 0, err
	}
	for p.pos < len(p.input) {
		p.skipSpace()
		if p.pos >= len(p.input) {
			break
		}
		c := p.input[p.pos]
		if c == '*' {
			p.pos++
			right, err := p.parseAtom()
			if err != nil {
				return 0, err
			}
			left *= right
		} else if c == '/' {
			p.pos++
			right, err := p.parseAtom()
			if err != nil {
				return 0, err
			}
			if right == 0 {
				return 0, fmt.Errorf("除以零")
			}
			left /= right
		} else {
			break
		}
	}
	return left, nil
}

func (p *exprParser) parseAtom() (float64, error) {
	p.skipSpace()
	if p.pos >= len(p.input) {
		return 0, fmt.Errorf("意外的表达式结尾")
	}
	if p.input[p.pos] == '(' {
		p.pos++
		v, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		p.skipSpace()
		if p.pos >= len(p.input) || p.input[p.pos] != ')' {
			return 0, fmt.Errorf("缺少右括号")
		}
		p.pos++
		return v, nil
	}
	// 解析数字
	start := p.pos
	if p.pos < len(p.input) && (p.input[p.pos] == '-' || p.input[p.pos] == '+') {
		p.pos++
	}
	for p.pos < len(p.input) && ((p.input[p.pos] >= '0' && p.input[p.pos] <= '9') || p.input[p.pos] == '.') {
		p.pos++
	}
	if start == p.pos {
		return 0, fmt.Errorf("期望数字，得到 %q", p.peek())
	}
	var v float64
	fmt.Sscan(p.input[start:p.pos], &v)
	return v, nil
}

func (p *exprParser) skipSpace() {
	for p.pos < len(p.input) && p.input[p.pos] == ' ' {
		p.pos++
	}
}

func (p *exprParser) peek() byte {
	if p.pos < len(p.input) {
		return p.input[p.pos]
	}
	return 0
}

// GrepParams grep 参数
type GrepParams struct {
	Pattern string `json:"pattern" jsonschema:"description=搜索的模式字符串"`
	Text    string `json:"text" jsonschema:"description=被搜索的文本"`
}

// GrepTool 在文本中搜索模式
func GrepTool(_ context.Context, p GrepParams) (string, error) {
	lines := strings.Split(p.Text, "\n")
	var matches []string
	for i, line := range lines {
		if strings.Contains(line, p.Pattern) {
			matches = append(matches, fmt.Sprintf("行 %d: %s", i+1, line))
		}
	}
	if len(matches) == 0 {
		return fmt.Sprintf("未找到匹配 %q 的行", p.Pattern), nil
	}
	return fmt.Sprintf("找到 %d 行匹配:\n%s", len(matches), strings.Join(matches, "\n")), nil
}

// DeleteUserParams 删除用户参数（危险工具，用于 HITL 演示）
type DeleteUserParams struct {
	Username string `json:"username" jsonschema:"description=要删除的用户名"`
	Reason   string `json:"reason" jsonschema:"description=删除原因"`
}

// DeleteUserTool 删除用户（危险操作，需要人工审批）
// 调用 hitl.InterruptForApproval 中断执行，等待人工审批后恢复
func DeleteUserTool(ctx context.Context, p DeleteUserParams) (string, error) {
	argsJSON := fmt.Sprintf(`{"username":"%s","reason":"%s"}`, p.Username, p.Reason)
	// 触发中断，等待人工审批
	err := hitl.InterruptForApproval(ctx, "delete_user", argsJSON)
	if err != nil {
		return "", err
	}
	// 审批通过后恢复执行
	return fmt.Sprintf("用户 %s 已被删除，原因: %s", p.Username, p.Reason), nil
}
