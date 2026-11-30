package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReadTMDBKeychain(t *testing.T) {
	for _, tc := range []struct {
		name, data, want string
		err              error
	}{
		{name: "token", data: " private-token\n", want: "private-token"},
		{name: "empty", data: " \n"},
		{name: "denied", data: "private-token", err: errors.New("private-token")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readTMDBKeychain(context.Background(), func(ctx context.Context) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("missing lookup timeout")
				}
				return []byte(tc.data), tc.err
			})
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatal("unexpected keychain lookup result")
			}
			if err != nil && strings.Contains(err.Error(), "private-token") {
				t.Fatal("secret exposed in error")
			}
		})
	}
}
