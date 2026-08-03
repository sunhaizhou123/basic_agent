package processing

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var ErrSensitiveMemory = errors.New("sensitive content cannot be stored as long-term memory")

type SensitivityClassifier interface {
	IsSensitive(ctx context.Context, content string) (bool, error)
}

type SanitizeResult struct {
	Allowed bool
	Reason  string
}

type MemorySanitizer struct {
	classifier SensitivityClassifier
	patterns   []sensitivePattern
}

type sensitivePattern struct {
	code    string
	pattern *regexp.Regexp
}

func NewMemorySanitizer(classifier SensitivityClassifier) *MemorySanitizer {
	return &MemorySanitizer{
		classifier: classifier,
		patterns: []sensitivePattern{
			{"private_key", regexp.MustCompile(`(?is)-----BEGIN (?:RSA |EC |OPENSSH |DSA |PGP )?PRIVATE KEY-----`)},
			{"ssh_key", regexp.MustCompile(`(?i)\bssh-(?:rsa|ed25519|dss)\s+[A-Za-z0-9+/]{40,}={0,3}`)},
			{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)},
			{"cloud_access_key", regexp.MustCompile(`\b(?:AKIA|ASIA|A3T[A-Z0-9]|GOOG)[A-Z0-9]{12,}\b`)},
			{"api_key", regexp.MustCompile(`(?i)\b(?:sk|rk|pk|api)[-_][A-Za-z0-9_-]{16,}\b`)},
			{"authorization", regexp.MustCompile(`(?i)\b(?:authorization|proxy-authorization)\s*:\s*(?:bearer|basic)\s+\S+`)},
			{"cookie", regexp.MustCompile(`(?i)\b(?:set-cookie|cookie)\s*:\s*[^;\r\n=]+=[^;\r\n]+`)},
			{"credential_assignment", regexp.MustCompile(`(?i)(?:api[_ -]?key|access[_ -]?token|refresh[_ -]?token|client[_ -]?secret|password|passwd|pwd|cookie|session[_ -]?id|secret)\s*(?:=|:|is|是|为)\s*["']?[^\s"'，。；;]{4,}`)},
			{"database_password", regexp.MustCompile(`(?i)(?:postgres|mysql|mongodb(?:\+srv)?|redis)://[^/\s:@]+:[^@\s/]+@`)},
		},
	}
}

func (s *MemorySanitizer) Check(ctx context.Context, content string) (SanitizeResult, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return SanitizeResult{Reason: "empty_content"}, nil
	}
	for _, pattern := range s.patterns {
		if pattern.pattern.MatchString(trimmed) {
			return SanitizeResult{Reason: pattern.code}, nil
		}
	}
	if containsPaymentCard(trimmed) {
		return SanitizeResult{Reason: "payment_card"}, nil
	}
	if hasHighEntropyCredential(trimmed) {
		return SanitizeResult{Reason: "high_entropy_secret"}, nil
	}
	if s.classifier != nil {
		sensitive, err := s.classifier.IsSensitive(ctx, trimmed)
		if err != nil {
			return SanitizeResult{}, err
		}
		if sensitive {
			return SanitizeResult{Reason: "model_sensitive"}, nil
		}
	}
	return SanitizeResult{Allowed: true}, nil
}

func (s *MemorySanitizer) Validate(ctx context.Context, content string) error {
	result, err := s.Check(ctx, content)
	if err != nil {
		return err
	}
	if !result.Allowed {
		return ErrSensitiveMemory
	}
	return nil
}

var entropyTokenPattern = regexp.MustCompile(`[A-Za-z0-9_+/=-]{24,}`)

func hasHighEntropyCredential(content string) bool {
	for _, token := range entropyTokenPattern.FindAllString(content, -1) {
		if len(token) > 512 || looksLikeUUID(token) || allSameClass(token) {
			continue
		}
		if shannonEntropy(token) >= 4.25 {
			return true
		}
	}
	return false
}

func allSameClass(value string) bool {
	var letters, digits, symbols int
	for _, r := range value {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		default:
			symbols++
		}
	}
	classes := 0
	for _, count := range []int{letters, digits, symbols} {
		if count > 0 {
			classes++
		}
	}
	return classes < 2
}

func looksLikeUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for _, index := range []int{8, 13, 18, 23} {
		if value[index] != '-' {
			return false
		}
	}
	return true
}

func shannonEntropy(value string) float64 {
	if value == "" {
		return 0
	}
	counts := map[rune]int{}
	for _, r := range value {
		counts[r]++
	}
	total := float64(len([]rune(value)))
	var entropy float64
	for _, count := range counts {
		probability := float64(count) / total
		entropy -= probability * math.Log2(probability)
	}
	return entropy
}

var cardCandidatePattern = regexp.MustCompile(`(?:\d[ -]?){13,19}`)

func containsPaymentCard(content string) bool {
	for _, candidate := range cardCandidatePattern.FindAllString(content, -1) {
		digits := strings.NewReplacer(" ", "", "-", "").Replace(candidate)
		if len(digits) < 13 || len(digits) > 19 {
			continue
		}
		if luhnValid(digits) {
			return true
		}
	}
	return false
}

func luhnValid(value string) bool {
	sum := 0
	parity := len(value) % 2
	for index, character := range value {
		digit, err := strconv.Atoi(string(character))
		if err != nil {
			return false
		}
		if index%2 == parity {
			digit *= 2
			if digit > 9 {
				digit -= 9
			}
		}
		sum += digit
	}
	return sum > 0 && sum%10 == 0
}
