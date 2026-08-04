package player

import (
	"context"
	"os/exec"
)

type command interface {
	Run() error
	Start() error
	Wait() error
}

type commandFactory func(context.Context, string, ...string) command

type commandExecutor interface {
	Run(context.Context, string, ...string) error
	Start(context.Context, string, ...string) error
}

type osCommandExecutor struct {
	newCommand commandFactory
}

func newOSCommandExecutor() commandExecutor {
	return osCommandExecutor{
		newCommand: func(ctx context.Context, name string, args ...string) command {
			return exec.CommandContext(ctx, name, args...)
		},
	}
}

func (executor osCommandExecutor) Run(ctx context.Context, name string, args ...string) error {
	return executor.newCommand(ctx, name, args...).Run()
}

func (executor osCommandExecutor) Start(ctx context.Context, name string, args ...string) error {
	process := executor.newCommand(ctx, name, args...)
	if err := process.Start(); err != nil {
		return err
	}
	go func() {
		_ = process.Wait()
	}()
	return nil
}
