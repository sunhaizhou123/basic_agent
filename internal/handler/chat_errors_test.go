package handler

import (
	"strings"
	"testing"
)

func TestFormatResumeFailure(t *testing.T) {
	tests := []struct {
		name        string
		rawError    string
		wantCode    string
		wantMessage string
	}{
		{
			name:        "lost child topology",
			rawError:    "no child agents leading to interrupted agent were found",
			wantCode:    "resume_topology_lost",
			wantMessage: "审批已接受，但系统无法恢复原子 Agent 的执行链路，本次操作未执行。请重新发起任务；若仍然失败，请联系管理员修复审批恢复配置。",
		},
		{
			name:        "path outside allowed root",
			rawError:    `文件路径超出允许范围: D:\hello_world\go.mod: 目标不在根目录 D:\VSCodeProjects\basic_agent 内`,
			wantCode:    "path_denied",
			wantMessage: `请求引用了允许目录外的路径，本次操作未执行。当前允许目录：D:\VSCodeProjects\basic_agent。请改用该目录内的目标后重新提交。`,
		},
		{
			name:        "unknown failure",
			rawError:    "unexpected internal failure",
			wantCode:    "resume_execution_failed",
			wantMessage: "审批后的执行未能完成，本次操作未执行。请重新发起任务；若仍然失败，请联系管理员查看服务端日志。",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, message := FormatResumeFailure(tt.rawError)
			if code != tt.wantCode {
				t.Fatalf("code = %q, want %q", code, tt.wantCode)
			}
			if message != tt.wantMessage {
				t.Fatalf("message = %q, want %q", message, tt.wantMessage)
			}
			if message == tt.rawError {
				t.Fatal("raw framework error must not be exposed as user-facing copy")
			}
		})
	}
}

func TestTerminalToolFailureCodes(t *testing.T) {
	for _, code := range []string{"path_denied", "resume_topology_lost"} {
		if !isTerminalToolFailureCode(code) {
			t.Fatalf("%q must stop the current run", code)
		}
	}
	if isTerminalToolFailureCode("batch_required") {
		t.Fatal("non-terminal planning feedback must remain model-visible")
	}
}

func TestUserFacingToolFailure(t *testing.T) {
	content := `{"error":{"code":"tool_execution_failed","message":"no child agents leading to interrupted agent were found"},"metadata":{"tool":"implementation_agent","phase":"execute"}}`
	code, message, failed := userFacingToolFailure(content)
	if !failed {
		t.Fatal("structured ToolResult error must be marked as failed")
	}
	if code != "resume_topology_lost" {
		t.Fatalf("code = %q, want %q", code, "resume_topology_lost")
	}
	if message == "" || strings.Contains(message, "no child agents") {
		t.Fatalf("message must explain the failure without exposing the raw framework error: %q", message)
	}
}
