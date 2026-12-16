package protocol

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestInstallOutcomes(t *testing.T) {
	for _, test := range []struct {
		name      string
		err       error
		code      string
		keepsRefs bool
	}{
		{"installed", nil, "", false},
		{"refused", fmt.Errorf("%w: wrong signature", ErrNotSent), "install_failed", true},
		{"cut off", context.DeadlineExceeded, "outcome_unknown", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
				if command.Op == "snapshot" {
					return Result{Elements: []Element{{Role: "button", Label: "Save", X: 1, Y: 1, Width: 10, Height: 10}}}, nil
				}
				calls++
				return Result{Text: "Installed"}, test.err
			})}
			printed := executor.Execute(context.Background(), Request{Op: "see"})
			response := executor.Execute(context.Background(), Request{Op: "install", Path: "/build.apk"})
			code := ""
			if response.Failure != nil {
				code = response.Failure.Code
			}
			_, kept := executor.resolve(printed.Elements[0].Ref)
			if code != test.code || calls != 1 || kept != test.keepsRefs {
				t.Fatalf("code = %q, calls = %d, refs kept = %v", code, calls, kept)
			}
		})
	}
}

type funcBackend func(Command) (Result, error)

func (f funcBackend) Call(_ context.Context, command Command) (Result, error) {
	if f == nil {
		return Result{}, errors.New("no backend")
	}
	return f(command)
}

func (f funcBackend) Close() error { return nil }
