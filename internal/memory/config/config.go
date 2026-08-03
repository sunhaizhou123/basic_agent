// Package config provides configuration types for the memory subsystem.
//
// This package has zero internal dependencies — it only depends on the standard library.
package config

import (
	"fmt"
	"time"
)

type ExtractionConfig struct {
	IdleTimeout             time.Duration
	MinMessages             int
	MinEffectiveTokens      int
	MaxSessionAge           time.Duration
	MaxSessionsPerScan      int
	ExcludeActiveSessions   bool
	ExcludeSubagentSessions bool
	ExcludeEphemeral        bool
	Model                   string
	Timeout                 time.Duration
	MaxRetries              int
}

type ConsolidationConfig struct {
	Interval            time.Duration
	CandidateThreshold  int
	MaxCandidatesPerRun int
}

type PolicyConfig struct {
	MinConfidence           float64
	MinImportance           float64
	RequireEvidence         bool
	MaxCandidatesPerSession int
}

type LimitsConfig struct {
	MaxActiveMemoriesPerUser int
	MaxRawCandidates         int
	MaxInjectedMemories      int
	MaxInjectedTokens        int
}

type TTLConfig struct {
	UserPreference time.Duration
}

type Config struct {
	Enabled                            bool
	GenerateMemories                   bool
	UseMemories                        bool
	DisableGenerationOnExternalContext bool
	Extraction                         ExtractionConfig
	Consolidation                      ConsolidationConfig
	Policy                             PolicyConfig
	Limits                             LimitsConfig
	TTL                                TTLConfig
	WorkerPollInterval                 time.Duration
	JobLease                           time.Duration
	CleanupInterval                    time.Duration
	LowValueUnusedAge                  time.Duration
}

func DefaultConfig() Config {
	return Config{
		Enabled:                            true,
		GenerateMemories:                   true,
		UseMemories:                        true,
		DisableGenerationOnExternalContext: true,
		Extraction: ExtractionConfig{
			IdleTimeout:             6 * time.Hour,
			MinMessages:             6,
			MinEffectiveTokens:      800,
			MaxSessionAge:           30 * 24 * time.Hour,
			MaxSessionsPerScan:      16,
			ExcludeActiveSessions:   true,
			ExcludeSubagentSessions: true,
			ExcludeEphemeral:        true,
			Timeout:                 90 * time.Second,
			MaxRetries:              3,
		},
		Consolidation: ConsolidationConfig{
			Interval:            24 * time.Hour,
			CandidateThreshold:  20,
			MaxCandidatesPerRun: 256,
		},
		Policy: PolicyConfig{
			MinConfidence:           0.70,
			MinImportance:           0.55,
			RequireEvidence:         true,
			MaxCandidatesPerSession: 3,
		},
		Limits: LimitsConfig{
			MaxActiveMemoriesPerUser: 100,
			MaxRawCandidates:         256,
			MaxInjectedMemories:      6,
			MaxInjectedTokens:        800,
		},
		WorkerPollInterval: 1 * time.Hour,
		JobLease:           15 * time.Minute,
		CleanupInterval:    24 * time.Hour,
		LowValueUnusedAge:  180 * 24 * time.Hour,
	}
}

func (c Config) Validate() error {
	if c.Extraction.IdleTimeout < 0 || c.Extraction.MaxSessionAge <= 0 || c.Extraction.Timeout <= 0 {
		return fmt.Errorf("memory extraction durations are invalid")
	}
	if c.Extraction.MinMessages < 0 || c.Extraction.MinEffectiveTokens < 0 ||
		c.Extraction.MaxSessionsPerScan <= 0 || c.Extraction.MaxRetries <= 0 {
		return fmt.Errorf("memory extraction limits are invalid")
	}
	if c.Consolidation.Interval <= 0 || c.Consolidation.CandidateThreshold <= 0 ||
		c.Consolidation.MaxCandidatesPerRun <= 0 {
		return fmt.Errorf("memory consolidation configuration is invalid")
	}
	if c.Policy.MinConfidence < 0 || c.Policy.MinConfidence > 1 ||
		c.Policy.MinImportance < 0 || c.Policy.MinImportance > 1 ||
		c.Policy.MaxCandidatesPerSession <= 0 {
		return fmt.Errorf("memory policy configuration is invalid")
	}
	if c.Limits.MaxActiveMemoriesPerUser <= 0 || c.Limits.MaxRawCandidates <= 0 ||
		c.Limits.MaxInjectedMemories <= 0 || c.Limits.MaxInjectedTokens <= 0 {
		return fmt.Errorf("memory limits must be positive")
	}
	if c.WorkerPollInterval <= 0 || c.JobLease <= 0 || c.CleanupInterval <= 0 {
		return fmt.Errorf("memory worker durations must be positive")
	}
	if c.JobLease <= c.Extraction.Timeout {
		return fmt.Errorf("memory job lease must be longer than the job timeout")
	}
	return nil
}
