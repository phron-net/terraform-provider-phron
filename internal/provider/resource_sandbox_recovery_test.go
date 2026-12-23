package provider

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// wrapped matches a sentence of a diagnostic however Terraform wraps its lines.
func wrapped(sentence string) *regexp.Regexp {
	words := strings.Fields(sentence)
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	return regexp.MustCompile(strings.Join(words, `\s+`))
}

func sameRequest(t *testing.T, requests []string) {
	t.Helper()
	for _, id := range requests {
		if id != requests[0] {
			t.Fatalf("the create was repeated with another request id: %v", requests)
		}
	}
}

// A create whose answer is lost is asked once more with the same request id: the Sandbox it made is in the state,
// tainted, so it is destroyed and not left behind.
func TestPlanApplySandboxAnswerLost(t *testing.T) {
	fake := newFakeSandboxService()
	fake.unanswered, fake.answersLost = connect.CodeUnknown, 1
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config:      sandboxConfig(""),
			ExpectError: wrapped("the answer was lost. The Sandbox sb-1 exists and is billed. The next apply replaces it, or delete it."),
		},
	)
	if len(fake.requests) != 2 {
		t.Fatalf("the create was sent %d times, want 2", len(fake.requests))
	}
	sameRequest(t, fake.requests)
	if n := fake.live(); n != 0 || fake.deletes != 1 {
		t.Fatalf("%d Sandboxes are left and %d were deleted, want 0 and 1", n, fake.deletes)
	}
}

// onlyTheLostAnswer matches a diagnostic that ends with the first call's error: nothing is said after it, so nothing
// is claimed to be billed or to be deletable.
var onlyTheLostAnswer = regexp.MustCompile(`the\s+answer\s+was\s+lost\s*$`)

// newAfterRemoved checks that the create after a removed one was sent with a new request id.
func newAfterRemoved(t *testing.T, requests []string) {
	t.Helper()
	if len(requests) != 3 || requests[1] != requests[0] || requests[2] == requests[0] {
		t.Fatalf("request ids %v, want the first twice and then a new one", requests)
	}
}

// A repeat that answers with a Sandbox already removed keeps nothing in the state, and the next apply makes a new one.
func TestPlanApplySandboxAnswerLostAndRemoved(t *testing.T) {
	fake := newFakeSandboxService()
	fake.unanswered, fake.answersLost, fake.givesUp = connect.CodeUnknown, 1, true
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(""),
			ExpectError: wrapped("the answer was lost. The create did not succeed: the Sandbox sb-1 was removed. " +
				"The next apply makes a new one."),
		},
		resource.TestStep{
			Config: sandboxConfig(""),
			Check:  resource.TestCheckResourceAttr(sandboxAddr, "id", "sb-2"),
		},
	)
	newAfterRemoved(t, fake.requests)
	// Only the second Sandbox was in the state to destroy.
	if fake.deletes != 1 {
		t.Fatalf("%d Sandboxes were deleted, want 1", fake.deletes)
	}
}

// The same for a Sandbox Template that is already deleted.
func TestPlanApplySandboxTemplateAnswerLostAndDeleted(t *testing.T) {
	fake := newFakeSandboxService()
	fake.unanswered, fake.answersLost, fake.givesUp = connect.CodeUnknown, 1, true
	config := templateConfig(imageSourceConfig("ghcr.io/example/agent:1"), "")
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: config,
			ExpectError: wrapped("the answer was lost. The create did not succeed: the Sandbox Template tpl-1 was removed. " +
				"The next apply makes a new one."),
		},
		resource.TestStep{
			Config: config,
			Check:  resource.TestCheckResourceAttr("phron_sandbox_template.agent", "id", "tpl-2"),
		},
	)
	newAfterRemoved(t, fake.requests)
}

// A repeat that answers with a quarantined Sandbox keeps it in the state and does not say that it can be deleted.
func TestPlanApplySandboxAnswerLostAndQuarantined(t *testing.T) {
	fake := newFakeSandboxService()
	fake.unanswered, fake.answersLost, fake.holds = connect.CodeUnknown, 1, true
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{Config: sandboxConfig(""), ExpectError: onlyTheLostAnswer},
	)
	if len(fake.requests) != 2 || fake.deletes != 1 {
		t.Fatalf("%d creates and %d deletes, want 2 and 1", len(fake.requests), fake.deletes)
	}
}

// A create that stays unanswered says that a Sandbox may exist and how to find it.
func TestPlanApplySandboxNeverAnswered(t *testing.T) {
	fake := newFakeSandboxService()
	fake.unanswered, fake.answersLost = connect.CodeUnavailable, 100
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(""),
			ExpectError: wrapped(`A Sandbox may have been created, and is then billed. List the Sandboxes of the default Workspace ` +
				`and look for "agent": delete it, or import it with terraform import phron_sandbox.<resource name> <Sandbox id>.`),
		},
	)
	if len(fake.requests) != 2*maxRetryAttempts {
		t.Fatalf("the create was sent %d times, want %d", len(fake.requests), 2*maxRetryAttempts)
	}
	sameRequest(t, fake.requests)
}

// A Sandbox that exists after a failed create says so, with its id.
func TestPlanApplySandboxTaintedSaysItIsBilled(t *testing.T) {
	paused := newFakeSandboxService()
	paused.pauseOnCreate = true
	unitTest(t, testAPI{Sandbox: paused},
		resource.TestStep{
			Config:      sandboxConfig(""),
			ExpectError: wrapped("The Sandbox sb-1 exists and is billed. The next apply replaces it, or delete it."),
		},
	)

	unnamed := newFakeSandboxService()
	unnamed.refuseStableName = true
	unitTest(t, testAPI{Sandbox: unnamed},
		resource.TestStep{
			Config: sandboxConfig(`  stable_name      = "agent-api"
  stable_name_auth = "api_key"`),
			ExpectError: wrapped("the name is taken. The Sandbox sb-1 exists and is billed. The next apply replaces it, or delete it."),
		},
	)
	if n := paused.live() + unnamed.live(); n != 0 {
		t.Fatalf("%d Sandboxes are left after the destroy", n)
	}
}

// The same for a Sandbox Template, from an image and from a Dockerfile.
func TestPlanApplySandboxTemplateAnswerLost(t *testing.T) {
	for _, source := range []string{imageSourceConfig("ghcr.io/example/agent:1"), `  dockerfile = "FROM alpine"`} {
		fake := newFakeSandboxService()
		fake.unanswered, fake.answersLost = connect.CodeUnknown, 1
		unitTest(t, testAPI{Sandbox: fake},
			resource.TestStep{
				Config:      templateConfig(source, ""),
				ExpectError: wrapped("the answer was lost. The Sandbox Template tpl-1 exists. The next apply replaces it, or delete it."),
			},
		)
		sameRequest(t, fake.requests)
		if n := fake.liveTemplates(); n != 0 || len(fake.requests) != 2 {
			t.Fatalf("%d templates are left after %d creates, want 0 after 2", n, len(fake.requests))
		}
	}
}

func TestPlanApplySandboxTemplateNeverAnswered(t *testing.T) {
	fake := newFakeSandboxService()
	fake.unanswered, fake.answersLost = connect.CodeUnavailable, 100
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config:      templateConfig(imageSourceConfig("ghcr.io/example/agent:1"), ""),
			ExpectError: wrapped("A Sandbox Template may have been created. List the Sandbox Templates of the default Workspace"),
		},
	)
	sameRequest(t, fake.requests)
}

// The repeat runs although the first call's context ended.
func TestAskAgainAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	err := askAgain(ctx, func(ctx context.Context) error {
		calls++
		return ctx.Err()
	})
	if err != nil || calls != 1 {
		t.Fatalf("askAgain after a cancel: %d calls, error %v", calls, err)
	}
}
