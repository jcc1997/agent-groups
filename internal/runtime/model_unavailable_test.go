package runtime

import (
	"testing"

	"agent-groups/internal/runtime/adapterproto"
)

func TestErrorFromProtoMapsModelUnavailable(t *testing.T) {
	err := errorFromProto(&adapterproto.Error{
		Code: "RUNTIME_ERROR", Message: "provider.model-not-found: model xyz not found", Retryable: true,
	})
	if err.Code != CodeModelUnavailable || err.Retryable {
		t.Fatalf("errorFromProto = (%q,%v), want (%q,false)", err.Code, err.Retryable, CodeModelUnavailable)
	}
}
