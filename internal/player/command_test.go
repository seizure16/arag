package player

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakeCommand struct {
	runErr     error
	startErr   error
	runCalls   int
	startCalls int
	waitCalls  chan struct{}
}

func (command *fakeCommand) Run() error {
	command.runCalls++
	return command.runErr
}

func (command *fakeCommand) Start() error {
	command.startCalls++
	return command.startErr
}

func (command *fakeCommand) Wait() error {
	command.waitCalls <- struct{}{}
	return nil
}

func TestCommandExecutorRunsAndPropagatesFailure(t *testing.T) {
	t.Parallel()

	want := errors.New("command failed")
	process := &fakeCommand{runErr: want, waitCalls: make(chan struct{}, 1)}
	ctx := context.Background()
	var receivedContext context.Context
	var receivedName string
	var receivedArgs []string
	executor := osCommandExecutor{newCommand: func(gotContext context.Context, name string, args ...string) command {
		receivedContext = gotContext
		receivedName = name
		receivedArgs = append([]string(nil), args...)
		return process
	}}

	err := executor.Run(ctx, "helper", "--open", "media")
	if !errors.Is(err, want) || process.runCalls != 1 {
		t.Fatalf("Run() error = %v, calls = %d", err, process.runCalls)
	}
	if receivedContext != ctx || receivedName != "helper" || !reflect.DeepEqual(receivedArgs, []string{"--open", "media"}) {
		t.Fatalf("command = %v, %q, %#v", receivedContext, receivedName, receivedArgs)
	}
}

func TestCommandExecutorStartsAndReapsWithoutWaiting(t *testing.T) {
	t.Parallel()

	process := &fakeCommand{waitCalls: make(chan struct{}, 1)}
	executor := osCommandExecutor{newCommand: func(context.Context, string, ...string) command {
		return process
	}}
	if err := executor.Start(context.Background(), "player", "media"); err != nil {
		t.Fatal(err)
	}
	if process.startCalls != 1 {
		t.Fatalf("Start() calls = %d, want 1", process.startCalls)
	}
	select {
	case <-process.waitCalls:
	case <-time.After(time.Second):
		t.Fatal("Start() did not arrange for the child process to be reaped")
	}
}

func TestCommandExecutorDoesNotWaitAfterStartFailure(t *testing.T) {
	t.Parallel()

	want := errors.New("start failed")
	process := &fakeCommand{startErr: want, waitCalls: make(chan struct{}, 1)}
	executor := osCommandExecutor{newCommand: func(context.Context, string, ...string) command {
		return process
	}}
	err := executor.Start(context.Background(), "player")
	if !errors.Is(err, want) {
		t.Fatalf("Start() error = %v, want %v", err, want)
	}
	select {
	case <-process.waitCalls:
		t.Fatal("Start() waited after the process failed to start")
	default:
	}
}
