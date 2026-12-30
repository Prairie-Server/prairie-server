package logredact

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type panickyError struct{}

func (panickyError) Error() string { panic("boom") }

type nilableError struct{}

func (*nilableError) Error() string { return "never called" }

func TestErrorText(t *testing.T) {
	t.Parallel()

	var typedNil *nilableError
	if got := ErrorText(typedNil); got != "<nil *logredact.nilableError>" {
		t.Errorf("typed nil = %q", got)
	}
	if got := ErrorText(panickyError{}); got != "<logredact.panickyError: Error panicked>" {
		t.Errorf("panicking Error = %q", got)
	}
	if got := ErrorText(errors.New("plain failure")); got != "plain failure" {
		t.Errorf("plain = %q", got)
	}

	quoted := ErrorText(fmt.Errorf("upload failed: PUT https://bucket.example/obj?X-Amz-Signature=deadbeef&other=1#frag: denied"))
	for _, leak := range []string{"deadbeef", "X-Amz-Signature", "#frag"} {
		if strings.Contains(quoted, leak) {
			t.Errorf("quoted URL leaked %q: %s", leak, quoted)
		}
	}
	if !strings.Contains(quoted, "bucket.example/obj") {
		t.Errorf("quoted URL lost its host and path: %s", quoted)
	}

	if got := sanitizeURLToken("https://example.com/path"); got != "https://example.com/path" {
		t.Errorf("credential-free URL changed: %q", got)
	}
}
