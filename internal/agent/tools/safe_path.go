package tools

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"basic_agent/internal/auth"
)

const (
	allowedDirEnv      = "ALLOWED_DIR"
	agentDBPathEnv     = "DB_PATH"
	defaultAgentDBPath = "./data/agent.db"
)

// SafePath is the exported form of safePath for use by ToolExecutor preflight
// validation. It validates that rawPath is accessible within the sandbox without
// actually performing any file operation. Returns nil if the path is allowed.
func SafePath(ctx context.Context, rawPath string) error {
	_, err := safePath(ctx, rawPath)
	return err
}

// safePath 校验文件工具使用的路径，并返回解析符号链接后的绝对路径。
//
// 安全策略（始终生效）：
//   - 拒绝空路径、相对路径和包含 .. 的路径
//   - 解析符号链接/junction
//   - 所有路径限制在沙箱根目录内：ALLOWED_DIR 显式配置时使用该目录，
//     否则回退到服务器启动时的工作目录。不再允许任意绝对路径。
//
// 访问控制分层：
//   - safePath 只做路径格式、链接解析和沙箱边界校验，不做业务级拒绝
//   - visitor 访问 Agent 自身数据（.env、数据库、密钥等）→ 直接拒绝
//   - 其余所有路径 → 通过 ACL + HITL 审批链处理
func safePath(ctx context.Context, rawPath string) (string, error) {
	if rawPath == "" {
		return "", fmt.Errorf("文件路径不能为空")
	}
	if containsParentTraversal(rawPath) {
		return "", fmt.Errorf("文件路径不允许包含 '..' 路径段: %s", rawPath)
	}

	cleaned := filepath.Clean(rawPath)
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("文件路径必须是绝对路径: %s", rawPath)
	}

	targetAbs, err := filepath.Abs(cleaned)
	if err != nil {
		return "", fmt.Errorf("无法解析文件绝对路径: %w", err)
	}

	// visitor 访问 Agent 自身数据 → 直接拒绝，不进审批链
	if err := checkAgentDataAccess(ctx, targetAbs); err != nil {
		return "", err
	}

	// 沙箱模式：所有文件操作限制在配置的根目录内。
	// ALLOWED_DIR 显式配置时使用该目录；未配置时回退到服务器启动时
	// 的工作目录（由 allowedRoot() 决定），而不是允许任意绝对路径。
	resolved, err := safePathConfined(targetAbs, rawPath)
	if err != nil {
		return "", err
	}
	// 对解析后的真实路径也做 Agent 数据检查（防止 symlink 别名绕过）
	if resolved != targetAbs {
		if err := checkAgentDataAccess(ctx, resolved); err != nil {
			return "", err
		}
	}
	return resolved, nil
}

// checkAgentDataAccess 阻止 visitor 角色访问 Agent 自身的系统数据。
// admin 不受此限制——所有操作走正常 ACL + HITL 审批链。
func checkAgentDataAccess(ctx context.Context, absPath string) error {
	ac := auth.GetAuthContext(ctx)
	if ac == nil || ac.Role != auth.RoleVisitor {
		return nil
	}

	databasePath, err := isConfiguredAgentDatabasePath(absPath)
	if err != nil {
		return fmt.Errorf("无法校验 Agent 数据库路径: %w", err)
	}
	if databasePath {
		return fmt.Errorf("安全策略：访客无法访问 Agent 系统数据库（%s）。如需操作，请联系管理员", filepath.Base(absPath))
	}

	parts := strings.FieldsFunc(absPath, func(r rune) bool {
		return r == '/' || r == '\\'
	})
	for _, part := range parts {
		name := strings.ToLower(strings.TrimSpace(part))
		if isAgentDataComponent(name) {
			return fmt.Errorf("安全策略：访客无法访问 Agent 系统数据（%s）。如需操作，请联系管理员", filepath.Base(absPath))
		}
	}
	return nil
}

// isConfiguredAgentDatabasePath 只保护本进程实际配置的 Agent 数据库及其
// WAL/SHM 文件。普通项目自己的 data 目录或 SQLite 文件不属于 Agent 系统数据。
func isConfiguredAgentDatabasePath(absPath string) (bool, error) {
	paths, err := configuredAgentDatabasePaths()
	if err != nil {
		return false, err
	}
	for _, candidate := range paths {
		if pathsEqual(absPath, candidate) {
			return true, nil
		}
	}
	return false, nil
}

func configuredAgentDatabasePaths() ([]string, error) {
	configured := strings.TrimSpace(os.Getenv(agentDBPathEnv))
	if configured == "" {
		configured = defaultAgentDBPath
	}

	dbAbs, err := filepath.Abs(filepath.Clean(configured))
	if err != nil {
		return nil, err
	}

	var paths []string
	for _, suffix := range []string{"", "-wal", "-shm"} {
		candidate := filepath.Clean(dbAbs + suffix)
		paths = appendUniquePath(paths, candidate)

		// 同时比较解析 symlink/junction 后的真实数据库路径，防止通过别名访问。
		resolved, resolveErr := resolveWithExistingAncestor(candidate)
		if resolveErr == nil {
			paths = appendUniquePath(paths, resolved)
		}
	}
	return paths, nil
}

func appendUniquePath(paths []string, candidate string) []string {
	for _, existing := range paths {
		if pathsEqual(existing, candidate) {
			return paths
		}
	}
	return append(paths, filepath.Clean(candidate))
}

func pathsEqual(left, right string) bool {
	left = filepath.Clean(left)
	right = filepath.Clean(right)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

// isAgentDataComponent 判断路径组件是否属于 Agent 系统数据。
func isAgentDataComponent(name string) bool {
	// 敏感目录
	switch name {
	case ".ssh", ".gnupg", ".aws", ".azure", ".kube":
		return true
	}

	// .env 及其变体
	if name == ".env" || strings.HasPrefix(name, ".env.") {
		return true
	}

	// 凭据/密钥文件
	switch name {
	case ".npmrc", ".pypirc", ".netrc", "credentials", "credentials.json",
		".git-credentials", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519":
		return true
	}

	// 密钥文件后缀。数据库由 isConfiguredAgentDatabasePath 精确识别，
	// 不应误伤普通项目自己的 .db/.sqlite 文件。
	for _, suffix := range []string{
		".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".kdbx",
	} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}

	return false
}

// safePathConfined 在 ALLOWED_DIR 模式下校验路径，阻止根目录逃逸。
func safePathConfined(targetAbs, rawPath string) (string, error) {
	rootAbs, rootReal, err := allowedRoot()
	if err != nil {
		return "", err
	}

	if err := requirePathWithin(rootAbs, targetAbs); err != nil {
		return "", fmt.Errorf("文件路径超出允许范围: %s: %w", rawPath, err)
	}

	targetReal, err := resolveWithExistingAncestor(targetAbs)
	if err != nil {
		return "", fmt.Errorf("无法安全解析文件路径 %s: %w", rawPath, err)
	}

	if err := requirePathWithin(rootReal, targetReal); err != nil {
		return "", fmt.Errorf("文件路径通过链接超出允许范围: %s: %w", rawPath, err)
	}

	return targetReal, nil
}

// allowedRoot 返回允许根目录的词法绝对路径和解析链接后的真实路径。
func allowedRoot() (string, string, error) {
	configured := os.Getenv(allowedDirEnv)
	if configured == "" {
		var err error
		configured, err = os.Getwd()
		if err != nil {
			return "", "", fmt.Errorf("无法获取当前工作目录: %w", err)
		}
	}

	rootAbs, err := filepath.Abs(filepath.Clean(configured))
	if err != nil {
		return "", "", fmt.Errorf("允许目录配置无效: %w", err)
	}

	rootReal, err := resolveExistingPath(rootAbs)
	if err != nil {
		return "", "", fmt.Errorf("无法解析允许目录 %s: %w", rootAbs, err)
	}
	rootReal, err = filepath.Abs(rootReal)
	if err != nil {
		return "", "", fmt.Errorf("无法解析允许目录绝对路径: %w", err)
	}

	info, err := os.Stat(rootReal)
	if err != nil {
		return "", "", fmt.Errorf("无法访问允许目录 %s: %w", rootReal, err)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("允许目录不是目录: %s", rootReal)
	}

	return rootAbs, filepath.Clean(rootReal), nil
}

// resolveWithExistingAncestor 解析 path 中所有已存在部分的链接。对于待创建
// 的文件或目录，逐级向上寻找最近的现存父路径，解析该父路径后再拼回剩余部分。
func resolveWithExistingAncestor(path string) (string, error) {
	current := filepath.Clean(path)
	var missingParts []string

	for {
		_, err := os.Lstat(current)
		switch {
		case err == nil:
			resolved, evalErr := resolveExistingPath(current)
			if evalErr != nil {
				return "", evalErr
			}
			parts := append([]string{resolved}, missingParts...)
			return filepath.Clean(filepath.Join(parts...)), nil
		case !errors.Is(err, fs.ErrNotExist):
			return "", err
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("找不到可验证的现存父目录")
		}
		missingParts = append([]string{filepath.Base(current)}, missingParts...)
		current = parent
	}
}

// requirePathWithin 使用 filepath.Rel 的平台语义比较路径。
func requirePathWithin(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("目标不在根目录 %s 内", root)
	}
	return nil
}

func containsParentTraversal(path string) bool {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if part == ".." {
			return true
		}
	}
	return false
}
