package contract_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
)

func TestEventsValidateAndRoundTrip(t *testing.T) {
	t.Parallel()
	request := contract.Request(value.NewID(), testutil.User(t, "1"), testutil.Amount(t, 100), "request-1")
	for _, event := range []contract.Event{request, request.Complete(contract.Succeeded, ""), request.Complete(contract.Failed, contract.NoFunds), request.Complete(contract.Failed, contract.NoAccount)} {
		body, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := contract.Decode(body, event.Type)
		if err != nil || decoded.MessageID != event.MessageID {
			t.Fatal(err)
		}
		if event.Queue() == "" {
			t.Fatal("missing queue")
		}
	}
	if request.Queue() != contract.RequestsQueue || request.Complete(contract.Succeeded, "").Queue() != contract.ResultsQueue {
		t.Fatal("routing")
	}
}
func TestMalformedAndInconsistentEventsAreRejected(t *testing.T) {
	t.Parallel()
	base := contract.Request(value.NewID(), testutil.User(t, "1"), testutil.Amount(t, 100), "request-1")
	for name, modify := range map[string]func(*contract.Event){
		"version": func(e *contract.Event) { e.Version = 2 }, "type": func(e *contract.Event) { e.Type = "other" }, "id": func(e *contract.Event) { e.MessageID = "bad" },
		"order": func(e *contract.Event) { e.OrderID = "bad" }, "user": func(e *contract.Event) { e.UserID = "0" }, "amount": func(e *contract.Event) { e.Amount = -1 },
		"time": func(e *contract.Event) { e.OccurredAt = time.Time{} }, "correlation": func(e *contract.Event) { e.CorrelationID = strings.Repeat("a", 129) },
		"request result": func(e *contract.Event) { e.Result = contract.Succeeded }, "request reason": func(e *contract.Event) { e.Reason = contract.NoFunds },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			event := base
			modify(&event)
			if event.Validate(contract.Requested) == nil {
				t.Fatal("accepted invalid event")
			}
		})
	}
	for _, event := range []contract.Event{base.Complete("unknown", ""), base.Complete(contract.Succeeded, contract.NoFunds), base.Complete(contract.Failed, ""), base.Complete(contract.Failed, "other")} {
		if event.Validate(contract.Completed) == nil {
			t.Fatal("accepted result")
		}
	}
	if base.Validate("unknown") == nil {
		t.Fatal("accepted unknown kind")
	}
	for _, body := range []string{`{}`, `null`, `{`, string(mustJSON(t, base)) + ` {}`, strings.Replace(string(mustJSON(t, base)), `"version":1`, `"version":1,"unknown":0`, 1)} {
		if _, err := contract.Decode([]byte(body), contract.Requested); err == nil {
			t.Fatal("accepted body", body)
		}
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
