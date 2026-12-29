package helper

import (
	"context"
	"os"
	"testing"
)

func TestRequestDescriptorContext(t *testing.T) {
	if RequestDescriptorFromContext(nil) != nil ||
		RequestDescriptorFromContext(context.Background()) != nil {
		t.Fatal("empty context returned a descriptor")
	}
	file, err := os.CreateTemp(t.TempDir(), "descriptor")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ctx := WithRequestDescriptor(nil, file)
	if RequestDescriptorFromContext(ctx) != file {
		t.Fatal("descriptor was not returned from context")
	}
	if !allowsRequestDescriptor("jail.start") || allowsRequestDescriptor("helper.info") {
		t.Fatal("descriptor operation allowlist is wrong")
	}
}
