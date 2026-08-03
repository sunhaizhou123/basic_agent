package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// BashParams Shell 命令执行参数
type BashParams struct {
	Command string `json:"command" jsonschema:"description=要执行的 shell 命令"`
	Timeout int    `json:"timeout,omitempty" jsonschema:"description=超时毫秒 默认120000"`
	WorkDir string `json:"work_dir,omitempty" jsonschema:"description=工作目录"`
}

// BashTool 执行 shell 命令（HITL Required，由框架 hitlTool 包装层统一拦截）
func BashTool(ctx context.Context, p BashParams) (string, error) {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 120000
	}

	// 使用 CommandContext 创建命令（与 cmd.Cancel 配合必须如此）
	cmdCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()

	// Windows 上 bash 会调用 WSL 导致乱码，改用 cmd.exe
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cmdCtx, "cmd.exe", "/c", p.Command)
	} else {
		cmd = exec.CommandContext(cmdCtx, "bash", "-c", p.Command)
	}
	if p.WorkDir != "" {
		safeWorkDir, err := safePath(ctx, p.WorkDir)
		if err != nil {
			return fmt.Sprintf("工作目录校验失败: %s", err.Error()), nil
		}
		info, err := os.Stat(safeWorkDir)
		if err != nil || !info.IsDir() {
			return "工作目录不存在或不是目录", nil
		}
		cmd.Dir = safeWorkDir
	}
	// 命令默认继承进程环境会把模型 API key、数据库口令等服务凭据暴露给
	// 任意获批 shell。这里只传递启动 shell 和基础本地化所需的白名单变量。
	cmd.Env = sanitizedCommandEnvironment()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	output := stdout.String()
	errOutput := stderr.String()

	var result strings.Builder
	if output != "" {
		result.WriteString(output)
	}
	if errOutput != "" {
		if result.Len() > 0 {
			result.WriteString("\n")
		}
		result.WriteString("[stderr] ")
		result.WriteString(errOutput)
	}

	if err != nil {
		if result.Len() == 0 {
			return fmt.Sprintf("命令执行失败: %v", err), nil
		}
		exitCode := 1
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
			if exitCode < 0 {
				exitCode = 1
			}
		}
		return result.String() + fmt.Sprintf("\n[exit code: %d]", exitCode), nil
	}

	if result.Len() == 0 {
		return "(命令执行成功，无输出)", nil
	}
	return result.String(), nil
}

var allowedCommandEnvironment = map[string]struct{}{
	"COLORTERM": {}, "COMSPEC": {}, "HOME": {}, "HOMEDRIVE": {}, "HOMEPATH": {},
	"LANG": {}, "LANGUAGE": {}, "LC_ALL": {}, "LC_CTYPE": {}, "NO_COLOR": {},
	"OS": {}, "PATH": {}, "PATHEXT": {}, "SYSTEMROOT": {}, "TEMP": {}, "TERM": {},
	"TMP": {}, "TMPDIR": {}, "USERPROFILE": {}, "WINDIR": {},
}

func sanitizedCommandEnvironment() []string {
	environment := make([]string, 0, len(allowedCommandEnvironment))
	for _, entry := range os.Environ() {
		name, _, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		if _, allowed := allowedCommandEnvironment[strings.ToUpper(name)]; allowed {
			environment = append(environment, entry)
		}
	}
	return environment
}
