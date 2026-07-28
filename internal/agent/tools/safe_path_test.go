package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"basic_agent/internal/auth"
)

func ctx() context.Context {
	return context.Background()
}

func visitorCtx() context.Context {
	return auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "test-visitor", Role: auth.RoleVisitor,
	})
}

func adminCtx() context.Context {
	return auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "test-admin", Role: auth.RoleAdmin,
	})
}

func TestSafePathRejectsEmptyPath(t *testing.T) {
	if _, err := safePath(ctx(), ""); err == nil {
		t.Fatal("空路径应该被拒绝")
	}
}

func TestSafePathRejectsRelativePath(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	if _, err := safePath(ctx(), filepath.Join("relative", "file.txt")); err == nil {
		t.Fatal("相对路径应该被拒绝")
	}
}

func TestSafePathRejectsParentTraversal(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	traversal := root + string(filepath.Separator) + ".." + string(filepath.Separator) + "outside.txt"
	if _, err := safePath(ctx(), traversal); err == nil {
		t.Fatal("包含 '..' 路径段的路径应该被拒绝")
	}
}

func TestSafePathAllowsDotsInsideFileName(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	path := filepath.Join(root, "report..draft.txt")
	if _, err := safePath(ctx(), path); err != nil {
		t.Fatalf("'..' 不是独立路径段时不应被误判: %v", err)
	}
}

func TestSafePathAllowsAbsolutePathInsideConfiguredRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	path := filepath.Join(root, "nested", "new.txt")
	got, err := safePath(ctx(), path)
	if err != nil {
		t.Fatalf("允许目录内的绝对路径不应该被拒绝: %v", err)
	}
	if got != filepath.Clean(path) {
		t.Fatalf("返回路径不符: got %q, want %q", got, filepath.Clean(path))
	}
}

func TestSafePathRejectsAbsolutePathOutsideConfiguredRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	if _, err := safePath(ctx(), filepath.Join(outside, "secret.txt")); err == nil {
		t.Fatal("允许目录外的绝对路径应该被拒绝")
	}
}

func TestSafePathDoesNotConfuseSiblingPrefixWithChild(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "workspace")
	sibling := filepath.Join(parent, "workspace-other")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(allowedDirEnv, root)

	if _, err := safePath(ctx(), filepath.Join(sibling, "secret.txt")); err == nil {
		t.Fatal("仅字符串前缀相同的兄弟目录不应被视为根目录子路径")
	}
}

func TestSafePathDefaultsToCurrentWorkingDirectory(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(cwd, ".safe-path-new-file")
	if _, err := safePath(ctx(), inside); err != nil {
		t.Fatalf("未配置允许目录时，工作目录内路径应该通过: %v", err)
	}

	// 未配置 ALLOWED_DIR 时，允许系统任意绝对路径——权限由 ACL + HITL 审批链控制
	parent := filepath.Dir(cwd)
	if parent == cwd {
		t.Skip("当前工作目录是卷根目录，无法构造工作目录外的兄弟路径")
	}
	outside := filepath.Join(parent, filepath.Base(cwd)+"-outside", "secret.txt")
	if _, err := safePath(ctx(), outside); err != nil {
		t.Fatalf("未配置 ALLOWED_DIR 时，任意绝对路径应该被允许: %v", err)
	}
}

func TestSafePathAllowsSystemAbsolutePathsWithoutAllowedDir(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)

	tmp := os.TempDir()
	safeFile := filepath.Join(tmp, "normal-user-file.txt")
	if err := os.WriteFile(safeFile, []byte("public"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := safePath(ctx(), safeFile)
	if err != nil {
		t.Fatalf("无 ALLOWED_DIR 时，系统绝对路径应该被允许: %v", err)
	}
	if got != filepath.Clean(safeFile) {
		t.Fatalf("返回路径不符: got %q, want %q", got, filepath.Clean(safeFile))
	}

	// 不存在的路径也应该通过（供 write 工具创建新文件）
	missing := filepath.Join(tmp, "not-yet-created", "new.txt")
	if _, err := safePath(ctx(), missing); err != nil {
		t.Fatalf("无 ALLOWED_DIR 时，尚不存在的绝对路径也应该通过: %v", err)
	}
}

// --- Agent 数据访问控制: visitor 拒绝, admin 通过 ---

func TestSafePathVisitorRejectsAgentData(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)
	tmp := os.TempDir()

	for _, relative := range []string{
		".env",
		".env.local",
		filepath.Join("data", "agent.db"),
		filepath.Join("data", "agent.db-wal"),
		filepath.Join("keys", "service.pem"),
		filepath.Join(".git", "config"),
	} {
		t.Run(relative, func(t *testing.T) {
			path := filepath.Join(tmp, relative)
			if _, err := safePath(visitorCtx(), path); err == nil {
				t.Fatalf("visitor 访问 Agent 数据 %q 应该被直接拒绝", relative)
			}
		})
	}
}

func TestSafePathAdminAllowedAgentData(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)
	tmp := os.TempDir()

	for _, relative := range []string{
		".env",
		filepath.Join("data", "agent.db"),
		filepath.Join(".git", "config"),
	} {
		t.Run(relative, func(t *testing.T) {
			path := filepath.Join(tmp, relative)
			if _, err := safePath(adminCtx(), path); err != nil {
				t.Fatalf("admin 访问 Agent 数据 %q 应该通过 safePath（由审批链控制）: %v", relative, err)
			}
		})
	}
}

func TestSafePathVisitorAllowedNormalFile(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)
	tmp := os.TempDir()

	normalFile := filepath.Join(tmp, "normal-user-file.txt")
	if err := os.WriteFile(normalFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := safePath(visitorCtx(), normalFile); err != nil {
		t.Fatalf("visitor 访问普通文件应该通过: %v", err)
	}
}

// --- ALLOWED_DIR 模式下的 Agent 数据访问控制 ---

func TestSafePathVisitorRejectsAgentDataInAllowedDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	for _, relative := range []string{
		".env",
		filepath.Join("data", "agent.db"),
		filepath.Join(".git", "config"),
	} {
		t.Run(relative, func(t *testing.T) {
			path := filepath.Join(root, relative)
			if _, err := safePath(visitorCtx(), path); err == nil {
				t.Fatalf("ALLOWED_DIR 模式下 visitor 访问 %q 应该被拒绝", relative)
			}
		})
	}
}

func TestSafePathAdminAllowedAgentDataInAllowedDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	for _, relative := range []string{
		".env",
		filepath.Join("data", "agent.db"),
		filepath.Join(".git", "config"),
	} {
		t.Run(relative, func(t *testing.T) {
			path := filepath.Join(root, relative)
			if _, err := safePath(adminCtx(), path); err != nil {
				t.Fatalf("ALLOWED_DIR 模式下 admin 访问 %q 应通过（由审批链控制）: %v", relative, err)
			}
		})
	}
}

// --- Glob / Grep 不暴露 Agent 数据（visitor 上下文）---

func TestGlobAndGrepDoNotExposeSensitiveFilesToVisitor(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("LEAK_MARKER=secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "visible.txt"), []byte("public marker"), 0o600); err != nil {
		t.Fatal(err)
	}

	vCtx := visitorCtx()
	globResult, err := GlobTool(vCtx, GlobParams{Path: root, Pattern: "*"})
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if strings.Contains(globResult, ".env") || strings.Contains(globResult, "LEAK_MARKER") {
		t.Fatalf("glob exposed a sensitive path to visitor: %q", globResult)
	}

	grepResult, err := GrepTool(vCtx, GrepParams{Path: root, Pattern: "LEAK_MARKER"})
	if err != nil {
		t.Fatalf("grep: %v", err)
	}
	if strings.Contains(grepResult, "LEAK_MARKER=secret") || strings.Contains(grepResult, ".env") {
		t.Fatalf("grep exposed sensitive content to visitor: %q", grepResult)
	}
}

func TestGlobDoesNotSkipNormalFilesForAdmin(t *testing.T) {
	unsetEnvForTest(t, allowedDirEnv)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "visible.txt"), []byte("public marker"), 0o600); err != nil {
		t.Fatal(err)
	}

	// admin 可以扫描到 .env（通过审批链控制实际操作）
	aCtx := adminCtx()
	globResult, err := GlobTool(aCtx, GlobParams{Path: root, Pattern: "*"})
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if !strings.Contains(globResult, "visible.txt") {
		t.Fatalf("glob 应该能看到普通文件: %q", globResult)
	}
	// admin 能看到 .env 存在（操作时由审批链控制）
	if !strings.Contains(globResult, ".env") {
		t.Fatalf("admin 的 glob 应该能看到 .env（操作由审批控制）: %q", globResult)
	}
}

// --- Symlink / Junction 测试（ALLOWED_DIR 模式）---

func TestSafePathValidatesNearestExistingParentForNewFile(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(allowedDirEnv, root)

	path := filepath.Join(existing, "new-dir", "new-file.txt")
	got, err := safePath(ctx(), path)
	if err != nil {
		t.Fatalf("最近现存父目录安全时，新文件路径应该通过: %v", err)
	}
	if got != filepath.Clean(path) {
		t.Fatalf("返回路径不符: got %q, want %q", got, filepath.Clean(path))
	}
}

func TestSafePathRejectsDirectorySymlinkEscapeForNewFile(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	link := filepath.Join(root, "escape")
	createDirectoryLinkOrSkip(t, outside, link)

	path := filepath.Join(link, "not-yet-created", "secret.txt")
	if _, err := safePath(ctx(), path); err == nil {
		t.Fatal("通过目录链接在根目录外创建文件应该被拒绝")
	}
}

func TestSafePathRejectsExistingFileSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "secret-link.txt")
	createSymlinkOrSkip(t, outsideFile, link)

	if _, err := safePath(ctx(), link); err == nil {
		t.Fatal("指向根目录外文件的链接应该被拒绝")
	}
}

func TestSafePathRejectsBrokenSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	link := filepath.Join(root, "broken-link.txt")
	createSymlinkOrSkip(t, filepath.Join(outside, "missing.txt"), link)

	if _, err := safePath(ctx(), link); err == nil {
		t.Fatal("无法解析目标的断链必须 fail closed")
	}
}

func TestSafePathResolvesSymlinkThatStaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	actual := filepath.Join(root, "actual")
	if err := os.Mkdir(actual, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(allowedDirEnv, root)

	link := filepath.Join(root, "inside-link")
	createDirectoryLinkOrSkip(t, actual, link)

	got, err := safePath(ctx(), filepath.Join(link, "new.txt"))
	if err != nil {
		t.Fatalf("仍在允许根目录内的链接不应该被拒绝: %v", err)
	}
	want := filepath.Join(actual, "new.txt")
	if got != want {
		t.Fatalf("应该返回链接解析后的路径: got %q, want %q", got, want)
	}
}

func TestSafePathRejectsMissingConfiguredRoot(t *testing.T) {
	missingRoot := filepath.Join(t.TempDir(), "missing")
	t.Setenv(allowedDirEnv, missingRoot)

	if _, err := safePath(ctx(), filepath.Join(missingRoot, "file.txt")); err == nil {
		t.Fatal("不存在的允许根目录配置必须 fail closed")
	}
}

func TestSafePathRejectsConfiguredRootThatIsAFile(t *testing.T) {
	dir := t.TempDir()
	rootFile := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(rootFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(allowedDirEnv, rootFile)

	if _, err := safePath(ctx(), rootFile); err == nil {
		t.Fatal("允许根目录配置为普通文件时必须 fail closed")
	}
}

func TestSafePathRejectsAliasToSensitiveFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	secret := filepath.Join(root, ".env")
	if err := os.WriteFile(secret, []byte("SECRET=must-not-leak"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "notes.txt")
	createSymlinkOrSkip(t, secret, alias)

	// visitor 通过 symlink 别名访问 Agent 数据 → resolved path 检查会拒绝
	if _, err := safePath(visitorCtx(), alias); err == nil {
		t.Fatal("visitor 通过 symlink 别名访问 Agent 数据应该被拒绝")
	}
}

func TestSafePathAdminAllowedSymlinkAliasToAgentData(t *testing.T) {
	root := t.TempDir()
	t.Setenv(allowedDirEnv, root)

	secret := filepath.Join(root, ".env")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "notes.txt")
	createSymlinkOrSkip(t, secret, alias)

	// admin 通过 symlink 别名访问 → 通过 safePath，由审批链控制
	if _, err := safePath(adminCtx(), alias); err != nil {
		t.Fatalf("admin symlink alias to agent data should pass safePath: %v", err)
	}
}

func TestSafePathUsesWindowsCaseInsensitiveComparison(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows 路径大小写语义测试")
	}

	root := t.TempDir()
	t.Setenv(allowedDirEnv, strings.ToUpper(root))
	target := strings.ToLower(filepath.Join(root, "new.txt"))

	if _, err := safePath(ctx(), target); err != nil {
		t.Fatalf("Windows 同一目录仅大小写不同时应该通过: %v", err)
	}
}

// --- helpers ---

func createSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("当前环境无法创建符号链接或 reparse point: %v", err)
	}
}

func createDirectoryLinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	} else if runtime.GOOS != "windows" {
		t.Skipf("当前环境无法创建目录符号链接: %v", err)
	}

	output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("当前环境无法创建 Windows junction: %v (%s)", err, strings.TrimSpace(string(output)))
	}
}

func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	oldValue, existed := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if existed {
			_ = os.Setenv(key, oldValue)
			return
		}
		_ = os.Unsetenv(key)
	})
}
