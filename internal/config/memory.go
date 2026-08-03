package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	memoryconfig "basic_agent/internal/memory/config"
)

func loadMemoryConfig() (memoryconfig.Config, error) {
	config := memoryconfig.DefaultConfig()
	var err error
	if config.Enabled, err = getEnvBool("MEMORY_ENABLED", config.Enabled); err != nil {
		return config, err
	}
	if config.GenerateMemories, err = getEnvBool("MEMORY_GENERATE_MEMORIES", config.GenerateMemories); err != nil {
		return config, err
	}
	if config.UseMemories, err = getEnvBool("MEMORY_USE_MEMORIES", config.UseMemories); err != nil {
		return config, err
	}
	if config.DisableGenerationOnExternalContext, err = getEnvBool(
		"MEMORY_DISABLE_GENERATION_ON_EXTERNAL_CONTEXT",
		config.DisableGenerationOnExternalContext,
	); err != nil {
		return config, err
	}

	durationFields := []struct {
		key    string
		target *time.Duration
	}{
		{"MEMORY_EXTRACTION_IDLE_TIMEOUT", &config.Extraction.IdleTimeout},
		{"MEMORY_EXTRACTION_MAX_SESSION_AGE", &config.Extraction.MaxSessionAge},
		{"MEMORY_EXTRACTION_TIMEOUT", &config.Extraction.Timeout},
		{"MEMORY_CONSOLIDATION_INTERVAL", &config.Consolidation.Interval},
		{"MEMORY_TTL_USER_PREFERENCE", &config.TTL.UserPreference},
		{"MEMORY_WORKER_POLL_INTERVAL", &config.WorkerPollInterval},
		{"MEMORY_JOB_LEASE", &config.JobLease},
		{"MEMORY_CLEANUP_INTERVAL", &config.CleanupInterval},
		{"MEMORY_LOW_VALUE_UNUSED_AGE", &config.LowValueUnusedAge},
	}
	for _, field := range durationFields {
		if *field.target, err = getEnvDuration(field.key, *field.target); err != nil {
			return config, err
		}
	}

	intFields := []struct {
		key    string
		target *int
	}{
		{"MEMORY_EXTRACTION_MIN_MESSAGES", &config.Extraction.MinMessages},
		{"MEMORY_EXTRACTION_MIN_EFFECTIVE_TOKENS", &config.Extraction.MinEffectiveTokens},
		{"MEMORY_EXTRACTION_MAX_SESSIONS_PER_SCAN", &config.Extraction.MaxSessionsPerScan},
		{"MEMORY_EXTRACTION_MAX_RETRIES", &config.Extraction.MaxRetries},
		{"MEMORY_CONSOLIDATION_CANDIDATE_THRESHOLD", &config.Consolidation.CandidateThreshold},
		{"MEMORY_CONSOLIDATION_MAX_CANDIDATES_PER_RUN", &config.Consolidation.MaxCandidatesPerRun},
		{"MEMORY_POLICY_MAX_CANDIDATES_PER_SESSION", &config.Policy.MaxCandidatesPerSession},
		{"MEMORY_LIMIT_MAX_ACTIVE_PER_USER", &config.Limits.MaxActiveMemoriesPerUser},
		{"MEMORY_LIMIT_MAX_RAW_CANDIDATES", &config.Limits.MaxRawCandidates},
		{"MEMORY_LIMIT_MAX_INJECTED_MEMORIES", &config.Limits.MaxInjectedMemories},
		{"MEMORY_LIMIT_MAX_INJECTED_TOKENS", &config.Limits.MaxInjectedTokens},
	}
	for _, field := range intFields {
		if *field.target, err = getEnvInt(field.key, *field.target); err != nil {
			return config, err
		}
	}

	boolFields := []struct {
		key    string
		target *bool
	}{
		{"MEMORY_EXTRACTION_EXCLUDE_ACTIVE_SESSIONS", &config.Extraction.ExcludeActiveSessions},
		{"MEMORY_EXTRACTION_EXCLUDE_SUBAGENT_SESSIONS", &config.Extraction.ExcludeSubagentSessions},
		{"MEMORY_EXTRACTION_EXCLUDE_EPHEMERAL_SESSIONS", &config.Extraction.ExcludeEphemeral},
		{"MEMORY_POLICY_REQUIRE_EVIDENCE", &config.Policy.RequireEvidence},
	}
	for _, field := range boolFields {
		if *field.target, err = getEnvBool(field.key, *field.target); err != nil {
			return config, err
		}
	}
	if config.Policy.MinConfidence, err = getEnvFloat(
		"MEMORY_POLICY_MIN_CONFIDENCE", config.Policy.MinConfidence,
	); err != nil {
		return config, err
	}
	if config.Policy.MinImportance, err = getEnvFloat(
		"MEMORY_POLICY_MIN_IMPORTANCE", config.Policy.MinImportance,
	); err != nil {
		return config, err
	}
	config.Extraction.Model = getEnv("MEMORY_EXTRACTION_MODEL", config.Extraction.Model)
	if err := config.Validate(); err != nil {
		return config, fmt.Errorf("memory configuration: %w", err)
	}
	return config, nil
}

func getEnvDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getEnv(key, ""))
	if raw == "" {
		return fallback, nil
	}
	if raw == "0" {
		return 0, nil
	}
	if strings.HasSuffix(raw, "d") {
		days, err := strconv.ParseFloat(strings.TrimSuffix(raw, "d"), 64)
		if err != nil {
			return 0, fmt.Errorf("%s must be a duration: %w", key, err)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration: %w", key, err)
	}
	return value, nil
}
