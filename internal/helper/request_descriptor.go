package helper

import (
	"context"
	"os"
)

type requestDescriptorKey struct{}

// WithRequestDescriptor attaches the validated ancillary descriptor for a
// request to its context.
func WithRequestDescriptor(ctx context.Context, file *os.File) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestDescriptorKey{}, file)
}

// RequestDescriptorFromContext returns the validated request descriptor.
func RequestDescriptorFromContext(ctx context.Context) *os.File {
	if ctx == nil {
		return nil
	}
	file, _ := ctx.Value(requestDescriptorKey{}).(*os.File)
	return file
}

func allowsRequestDescriptor(operation string) bool {
	return operation == "jail.start"
}
