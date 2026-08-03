package agent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"basic_agent/internal/securityguard"

	"github.com/cloudwego/eino/components/tool/utils"
)

type testBashParams struct {
	Command string `json:"command"`
	WorkDir string `json:"work_dir,omitempty"`
}

type countingPermissionEvaluator struct {
	calls int
}

func (e *countingPermissionEvaluator) Evaluate(context.Context, PermissionRequest) (PermissionEvaluation, error) {
	e.calls++
	return PermissionEvaluation{Decision: PermissionAsk}, nil
}

func TestExtractBashPaths(t *testing.T) {
	paths, err := extractBashPaths(`{"command":"cmd.exe /c \"mkdir D:\\hello 2>nul & D:\\go\\bin\\go.exe version\"","work_dir":"D:\\hello"}`)
	if err != nil {
		t.Fatalf("extractBashPaths() error = %v", err)
	}
	// The work_dir and command reference are de-duplicated.
	want := []string{`D:\hello`, `D:\go\bin\go.exe`}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("extractBashPaths() = %#v, want %#v", paths, want)
	}
}

func TestValidateBashPathsBeforeApproval(t *testing.T) {
	var validated []string
	executor := &ToolExecutor{
		pathValidator: func(_ context.Context, path string) error {
			validated = append(validated, path)
			return nil
		},
	}
	err := executor.validateToolPaths(context.Background(), "bash", `{"command":"if exist D:\\hello (dir D:\\hello) else echo missing"}`)
	if err != nil {
		t.Fatalf("validateToolPaths() error = %v", err)
	}
	want := []string{`D:\hello`}
	if !reflect.DeepEqual(validated, want) {
		t.Fatalf("validated paths = %#v, want %#v", validated, want)
	}
}

func TestValidateBashWithoutAbsolutePath(t *testing.T) {
	called := false
	executor := &ToolExecutor{
		pathValidator: func(_ context.Context, path string) error {
			called = true
			return nil
		},
	}
	if err := executor.validateToolPaths(context.Background(), "bash", `{"command":"go version"}`); err != nil {
		t.Fatalf("validateToolPaths() error = %v", err)
	}
	if called {
		t.Fatal("path validator must not be called when the command contains no absolute path")
	}
}

func TestValidateBashUsesRequestedDriveRootBeforeApproval(t *testing.T) {
	var validated []string
	executor := &ToolExecutor{
		pathValidator: func(_ context.Context, path string) error {
			validated = append(validated, path)
			return nil
		},
	}
	ctx := securityguard.WithOriginalPrompt(context.Background(), "在D盘根目录下创建一个 Go 项目")
	if err := executor.validateToolPaths(ctx, "bash", `{"command":"go version"}`); err != nil {
		t.Fatalf("validateToolPaths() error = %v", err)
	}
	want := []string{`D:\`}
	if !reflect.DeepEqual(validated, want) {
		t.Fatalf("validated paths = %#v, want %#v", validated, want)
	}
}

func TestExecuteRejectsBashPathBeforePermissionAndRawTool(t *testing.T) {
	registry := NewToolRegistry()
	rawCalls := 0
	bashTool, err := utils.InferTool[testBashParams, string](
		"bash",
		"test shell",
		func(context.Context, testBashParams) (string, error) {
			rawCalls++
			return "unexpected execution", nil
		},
	)
	if err != nil {
		t.Fatalf("InferTool() error = %v", err)
	}
	if err := registry.RegisterWithMeta(bashTool, ToolMeta{Destructive: true, HITLRequired: true}); err != nil {
		t.Fatalf("RegisterWithMeta() error = %v", err)
	}

	permissions := &countingPermissionEvaluator{}
	executor := NewToolExecutor(
		registry,
		WithPermissionEvaluator(permissions),
		WithPathValidator(func(_ context.Context, path string) error {
			if path == `D:\hello` {
				return errors.New(`目标不在根目录 D:\VSCodeProjects\basic_agent 内`)
			}
			return nil
		}),
	)
	result, err := executor.Execute(context.Background(), ToolExecutionCall{
		Name:      "bash",
		Arguments: `{"command":"if exist D:\\hello (dir D:\\hello) else echo missing"}`,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.Error == nil || result.Error.Code != "path_denied" {
		t.Fatalf("result error = %#v, want path_denied", result.Error)
	}
	if permissions.calls != 0 {
		t.Fatalf("permission evaluator calls = %d, want 0", permissions.calls)
	}
	if rawCalls != 0 {
		t.Fatalf("raw tool calls = %d, want 0", rawCalls)
	}
}
