package service

import (
	"sync/atomic"
	"time"
)

type Metrics struct {
	extractionTotal              atomic.Int64
	extractionNoOutputTotal      atomic.Int64
	candidateTotal               atomic.Int64
	rejectedSensitiveTotal       atomic.Int64
	rejectedLowValueTotal        atomic.Int64
	consolidationTotal           atomic.Int64
	createdTotal                 atomic.Int64
	updatedTotal                 atomic.Int64
	supersededTotal              atomic.Int64
	retrievalTotal               atomic.Int64
	injectedTotal                atomic.Int64
	injectedTokens               atomic.Int64
	backgroundTaskDurationMillis atomic.Int64
	backgroundTaskFailureTotal   atomic.Int64
}

func NewMetrics() *Metrics { return &Metrics{} }

func (m *Metrics) Snapshot() map[string]int64 {
	if m == nil {
		return map[string]int64{}
	}
	return map[string]int64{
		"memory_extraction_total":                m.extractionTotal.Load(),
		"memory_extraction_no_output_total":      m.extractionNoOutputTotal.Load(),
		"memory_candidate_total":                 m.candidateTotal.Load(),
		"memory_rejected_sensitive_total":        m.rejectedSensitiveTotal.Load(),
		"memory_rejected_low_value_total":        m.rejectedLowValueTotal.Load(),
		"memory_consolidation_total":             m.consolidationTotal.Load(),
		"memory_created_total":                   m.createdTotal.Load(),
		"memory_updated_total":                   m.updatedTotal.Load(),
		"memory_superseded_total":                m.supersededTotal.Load(),
		"memory_retrieval_total":                 m.retrievalTotal.Load(),
		"memory_injected_total":                  m.injectedTotal.Load(),
		"memory_injected_tokens":                 m.injectedTokens.Load(),
		"memory_background_task_duration":        m.backgroundTaskDurationMillis.Load(),
		"memory_background_task_duration_millis": m.backgroundTaskDurationMillis.Load(),
		"memory_background_task_failure_total":   m.backgroundTaskFailureTotal.Load(),
	}
}

func (m *Metrics) observeDuration(duration time.Duration) {
	if m != nil {
		millis := duration.Milliseconds()
		m.backgroundTaskDurationMillis.Store(millis)
	}
}
