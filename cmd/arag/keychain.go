package main

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// keychainOutput captures the secret in memory, never in arguments or logs.
func keychainOutput(ctx context.Context) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("macOS keychain is unavailable")
	}
	return exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "com.arag.tmdb", "-a", "tmdb", "-w").Output()
}

func readTMDBKeychain(ctx context.Context, output func(context.Context) ([]byte, error)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := output(ctx)
	if err != nil {
		return "", errors.New("TMDB keychain lookup failed")
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("TMDB keychain item is empty")
	}
	return token, nil
}
