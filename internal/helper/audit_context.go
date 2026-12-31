package helper

import (
	"context"
	"sync"
)

type auditDetailContextKey struct{}

type auditDetailCollector struct {
	mu    sync.Mutex
	value string
}

// WithAuditDetail attaches a request-scoped audit detail collector to ctx.
func WithAuditDetail(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditDetailContextKey{}, &auditDetailCollector{})
}

// SetAuditDetail records bounded operation-specific audit detail for the active
// request. Callers must pass already sanitised, canonical values only.
func SetAuditDetail(ctx context.Context, detail string) {
	collector, _ := ctx.Value(auditDetailContextKey{}).(*auditDetailCollector)
	if collector == nil {
		return
	}
	collector.mu.Lock()
	collector.value = detail
	collector.mu.Unlock()
}

// ReadAuditDetail returns the operation-specific audit detail collected for ctx.
func ReadAuditDetail(ctx context.Context) string {
	collector, _ := ctx.Value(auditDetailContextKey{}).(*auditDetailCollector)
	if collector == nil {
		return ""
	}
	collector.mu.Lock()
	defer collector.mu.Unlock()
	return collector.value
}
