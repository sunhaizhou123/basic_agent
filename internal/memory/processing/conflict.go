package processing

import (
	"regexp"
	"strings"

	"basic_agent/internal/memory/domain"
)

type ConflictDecision string

const (
	ConflictDistinct  ConflictDecision = "distinct"
	ConflictExact     ConflictDecision = "exact"
	ConflictMerge     ConflictDecision = "merge"
	ConflictSupersede ConflictDecision = "supersede"
	ConflictReview    ConflictDecision = "review"
)

type MemoryConflictResolver struct {
	duplicateThreshold float64
	conflictThreshold  float64
}

func NewMemoryConflictResolver() *MemoryConflictResolver {
	return &MemoryConflictResolver{duplicateThreshold: 0.90, conflictThreshold: 0.72}
}

func (r *MemoryConflictResolver) Resolve(candidate domain.MemoryCandidate, existing domain.Memory) ConflictDecision {
	if !sameCandidateMemoryPartition(candidate, existing) {
		return ConflictDistinct
	}
	if candidate.ContentHash != "" && candidate.ContentHash == existing.ContentHash {
		return ConflictExact
	}
	if candidate.Type != existing.Type || candidate.Scope != existing.Scope {
		return ConflictDistinct
	}
	similarity := lexicalSimilarity(candidate.Content, existing.Content)
	if similarity >= r.duplicateThreshold {
		return ConflictMerge
	}
	conceptSimilarity := lexicalSimilarity(conceptText(candidate.Content), conceptText(existing.Content))
	if conceptSimilarity >= r.conflictThreshold {
		if candidate.Confidence >= existing.Confidence {
			return ConflictSupersede
		}
		return ConflictReview
	}
	return ConflictDistinct
}

func sameCandidateMemoryPartition(candidate domain.MemoryCandidate, existing domain.Memory) bool {
	if candidate.TenantID != existing.TenantID || candidate.UserID != existing.UserID ||
		candidate.Scope != existing.Scope {
		return false
	}
	switch candidate.Scope {
	case domain.ScopeUser:
		return true
	case domain.ScopeProject, domain.ScopeUserProject:
		return candidate.ProjectID == existing.ProjectID
	case domain.ScopeAgent:
		return candidate.ProjectID == existing.ProjectID && candidate.AgentID == existing.AgentID
	case domain.ScopeSession:
		return candidate.SourceSessionID == existing.SessionID
	default:
		return false
	}
}

var versionValuePattern = regexp.MustCompile(`(?i)\b(?:v|go|node|python)?\s*\d+(?:\.\d+){0,3}\b`)

func conceptText(content string) string {
	return strings.TrimSpace(versionValuePattern.ReplaceAllString(domain.NormalizeContent(content), " version "))
}
