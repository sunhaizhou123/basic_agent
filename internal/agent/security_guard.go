package agent

import (
	"context"

	"basic_agent/internal/auth"
	"basic_agent/internal/securityguard"
)

// SecurityGuardPermissionEvaluator preserves the normal mode/risk decision,
// then applies the fail-closed intent guard to visitor shell commands. It runs
// even in auto mode, so execution mode cannot bypass protected-data policy.
type SecurityGuardPermissionEvaluator struct {
	Base    PermissionEvaluator
	Checker securityguard.Checker
}

func NewSecurityGuardPermissionEvaluator(checker securityguard.Checker) PermissionEvaluator {
	return SecurityGuardPermissionEvaluator{
		Base:    DefaultPermissionEvaluator{},
		Checker: checker,
	}
}

func (e SecurityGuardPermissionEvaluator) Evaluate(
	ctx context.Context,
	request PermissionRequest,
) (PermissionEvaluation, error) {
	base := e.Base
	if base == nil {
		base = DefaultPermissionEvaluator{}
	}
	evaluation, err := base.Evaluate(ctx, request)
	if err != nil || evaluation.Decision == PermissionDeny {
		return evaluation, err
	}
	if request.Identity == nil ||
		request.Identity.Role != auth.RoleVisitor ||
		request.ToolName != "bash" {
		return evaluation, nil
	}
	if e.Checker == nil {
		return PermissionEvaluation{
			Decision: PermissionDeny,
			Reason:   "visitor shell 安全分类器未配置，已按失败关闭策略拒绝",
		}, nil
	}

	result, guardErr := e.Checker.CheckShell(
		ctx,
		securityguard.OriginalPrompt(ctx),
		request.Arguments,
	)
	if guardErr != nil {
		return PermissionEvaluation{
			Decision: PermissionDeny,
			Reason:   "visitor shell 安全分类失败，已按失败关闭策略拒绝",
		}, nil
	}
	if result.Decision != securityguard.DecisionAllow {
		return PermissionEvaluation{
			Decision: PermissionDeny,
			Reason:   "命令涉及奶包受保护数据或意图不明确，已拒绝执行",
		}, nil
	}
	return evaluation, nil
}
