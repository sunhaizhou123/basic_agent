package tools

import (
	"context"
	"fmt"
	"strings"
)

// CalculatorParams 计算器参数
type CalculatorParams struct {
	Expression string `json:"expression" jsonschema:"description=数学表达式，如 2+3*4"`
}

// CalculatorTool 计算数学表达式
func CalculatorTool(_ context.Context, p CalculatorParams) (string, error) {
	expr := strings.TrimSpace(p.Expression)
	// 限制表达式长度和嵌套深度，防止深层嵌套括号导致递归解析器栈溢出/OOM
	const maxExprLen = 1000
	const maxNesting = 200
	if len(expr) > maxExprLen {
		return fmt.Sprintf("表达式过长（最多 %d 字符）", maxExprLen), nil
	}
	depth := 0
	for _, c := range expr {
		if !((c >= '0' && c <= '9') || c == '+' || c == '-' || c == '*' || c == '/' || c == '(' || c == ')' || c == ' ' || c == '.') {
			return fmt.Sprintf("不安全的表达式: %s", expr), nil
		}
		if c == '(' {
			depth++
			if depth > maxNesting {
				return fmt.Sprintf("表达式嵌套过深（最多 %d 层）", maxNesting), nil
			}
		} else if c == ')' {
			depth--
			if depth < 0 {
				return "括号不匹配", nil
			}
		}
	}
	if depth != 0 {
		return "括号不匹配", nil
	}
	result, err := evalSimple(expr)
	if err != nil {
		return fmt.Sprintf("计算失败: %v", err), nil
	}
	return fmt.Sprintf("%s = %v", expr, result), nil
}

// evalSimple 简易表达式求值
func evalSimple(expr string) (float64, error) {
	parser := &exprParser{input: expr}
	return parser.parseExpr()
}

type exprParser struct {
	input string
	pos   int
}

func (p *exprParser) parseExpr() (float64, error) { return p.parseAddSub() }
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
	if n, err := fmt.Sscan(p.input[start:p.pos], &v); n != 1 || err != nil {
		return 0, fmt.Errorf("invalid number: %q", p.input[start:p.pos])
	}
	return v, nil
}
