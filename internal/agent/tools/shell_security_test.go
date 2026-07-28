package tools

import (
	"context"
	"strings"
	"testing"

	"basic_agent/internal/auth"
	"basic_agent/internal/background"
)

func TestSanitizedCommandEnvironmentDoesNotExposeServiceSecrets(t *testing.T) {
	t.Setenv("BASIC_AGENT_TEST_API_KEY", "must-not-leak")
	t.Setenv("PATH", "safe-test-path")

	environment := strings.Join(sanitizedCommandEnvironment(), "\n")
	if strings.Contains(environment, "BASIC_AGENT_TEST_API_KEY") || strings.Contains(environment, "must-not-leak") {
		t.Fatalf("sanitized command environment exposed a service secret: %q", environment)
	}
	if !strings.Contains(strings.ToUpper(environment), "PATH=SAFE-TEST-PATH") {
		t.Fatalf("sanitized command environment omitted PATH: %q", environment)
	}
}

func TestBackgroundToolsEnforceTaskOwner(t *testing.T) {
	manager := background.NewManager()
	SetBackgroundManager(manager)
	t.Cleanup(func() { SetBackgroundManager(nil) })

	taskID := manager.Start("", "", "owner-1")
	foreignContext := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "owner-2", Role: auth.RoleVisitor,
	})

	output, err := TaskOutputTool(foreignContext, TaskOutputParams{TaskID: taskID})
	if err != nil || !strings.Contains(output, "无权") {
		t.Fatalf("foreign task output result = %q, err=%v", output, err)
	}
	stopped, err := TaskStopTool(foreignContext, TaskStopParams{TaskID: taskID})
	if err != nil || !strings.Contains(stopped, "无权") {
		t.Fatalf("foreign task stop result = %q, err=%v", stopped, err)
	}
}
