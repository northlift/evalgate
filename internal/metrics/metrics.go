// Package metrics exposes bounded-cardinality Prometheus metrics for
// evaluation outcome, duration, concurrency, reconciliation and recovery.
package metrics

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	evaluationsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "evalgate_evaluations_total",
		Help: "Completed agent evaluation decisions by bounded outcome label.",
	}, []string{"outcome"})

	evaluationDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "evalgate_evaluation_duration_seconds",
		Help:    "End-to-end evaluation duration from workload start to terminal decision.",
		Buckets: prometheus.DefBuckets,
	})

	activeEvaluations = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "evalgate_active_evaluations",
		Help: "Current active evaluation execution Jobs in the controller namespace.",
	})

	queueDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "evalgate_queue_depth",
		Help: "Current number of AgentEvaluation requests waiting in the Queued phase.",
	})

	reconcileErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "evalgate_reconcile_errors_total",
		Help: "Controller reconciliation errors.",
	})

	timeoutCount = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "evalgate_evaluation_timeouts_total",
		Help: "Evaluations terminated because the workload deadline was exceeded.",
	})

	retryCount = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "evalgate_execution_retries_total",
		Help: "Bounded execution retries scheduled after worker failure.",
	})

	cleanupFailures = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "evalgate_cleanup_failures_total",
		Help: "Failures while deleting owned execution resources.",
	})
)

func init() {
	ctrlmetrics.Registry.MustRegister(
		evaluationsTotal,
		evaluationDuration,
		activeEvaluations,
		queueDepth,
		reconcileErrors,
		timeoutCount,
		retryCount,
		cleanupFailures,
	)
}

// RecordDecision increments the terminal outcome counter with a bounded label.
func RecordDecision(outcome string) {
	evaluationsTotal.WithLabelValues(strings.ToLower(outcome)).Inc()
}

// ObserveDuration records one terminal evaluation duration in seconds.
func ObserveDuration(seconds float64) {
	if seconds < 0 {
		seconds = 0
	}
	evaluationDuration.Observe(seconds)
}

// SetActiveEvaluations sets the current active execution gauge.
func SetActiveEvaluations(count float64) {
	activeEvaluations.Set(count)
}

// SetQueueDepth sets the current queued request gauge.
func SetQueueDepth(count float64) {
	queueDepth.Set(count)
}

// IncReconcileError increments the controller reconciliation error counter.
func IncReconcileError() {
	reconcileErrors.Inc()
}

// IncTimeout increments the deadline timeout counter.
func IncTimeout() {
	timeoutCount.Inc()
}

// IncRetry increments the retry counter.
func IncRetry() {
	retryCount.Inc()
}

// IncCleanupFailure increments the cleanup failure counter.
func IncCleanupFailure() {
	cleanupFailures.Inc()
}
