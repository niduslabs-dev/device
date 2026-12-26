package protocol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestSetSaysWhatIsSetEvenWhenNothingElseChanged(t *testing.T) {
	var sent []Command
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return Result{Elements: []Element{{Role: "button", Label: "Save", X: 1, Y: 1, Width: 10, Height: 10}}}, nil
		}
		sent = append(sent, command)
		return Result{}, nil
	})}
	ref := executor.Execute(context.Background(), Request{Op: "see"}).Elements[0].Ref
	response := executor.Execute(context.Background(), Request{Op: "set", Setting: Appearance, Value: "dark"})
	if response.Failure != nil || !strings.HasPrefix(response.Note, "Appearance is dark") || response.Changes == nil || response.Elements[0].Ref != ref {
		t.Fatalf("%+v, %+v", response.Failure, response.Result)
	}
	if len(sent) != 1 || !reflect.DeepEqual(sent[0], Command{Op: "set", Setting: Appearance, Value: "dark"}) {
		t.Fatalf("sent %+v", sent)
	}
}

func TestSetWithNoScreenToRead(t *testing.T) {
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return Result{}, errors.New("open an app first")
		}
		return Result{}, nil
	})}
	response := executor.Execute(context.Background(), Request{Op: "set", Setting: TextSize, Value: "large"})
	if response.Failure != nil || response.Text != "Text size is large until done." {
		t.Fatalf("%+v, %+v", response.Failure, response.Result)
	}
}

func TestSetFailures(t *testing.T) {
	for code, failed := range map[string]error{
		"not_sent":        fmt.Errorf("%w: the phone is locked", ErrNotSent),
		"outcome_unknown": errors.New("connection lost"),
	} {
		calls := 0
		executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
			if command.Op == "snapshot" {
				return Result{Elements: []Element{{Role: "button", Label: "Save"}}}, nil
			}
			calls++
			return Result{}, failed
		})}
		response := executor.Execute(context.Background(), Request{Op: "set", Setting: Appearance, Value: "dark"})
		if response.Failure == nil || response.Failure.Code != code || calls != 1 {
			t.Fatalf("%+v after %d calls, want %s", response.Failure, calls, code)
		}
	}
}

func TestSetTakesOnlyKnownValues(t *testing.T) {
	for _, request := range []Request{
		{Op: "set"}, {Op: "set", Setting: "font", Value: "large"}, {Op: "set", Setting: Appearance, Value: "auto"},
		{Op: "set", Setting: TextSize, Value: "2.0"}, {Op: "set", Setting: Appearance, Value: "dark", Expect: "x"},
	} {
		if request.Validate() == nil {
			t.Errorf("%+v was accepted", request)
		}
	}
	for name, values := range SettingValues {
		for _, value := range values {
			if err := (Request{Op: "set", Setting: name, Value: value}).Validate(); err != nil {
				t.Error(err)
			}
		}
	}
}
