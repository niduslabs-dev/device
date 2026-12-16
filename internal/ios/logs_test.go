package ios

import "testing"

func TestLogPredicateQuotesTheProcessName(t *testing.T) {
	want := `process == "My \"App\"" AND eventType == logEvent AND NOT (subsystem BEGINSWITH "com.apple.")`
	if got := logPredicate(`My "App"`); got != want {
		t.Fatalf("got %s", got)
	}
}
