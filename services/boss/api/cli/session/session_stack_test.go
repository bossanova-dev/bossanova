package session

import (
	"bytes"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func TestStackOnSendsThePRAndTheCaller_Sessions_AC559107(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want int32
		bad  bool
	}{
		{arg: "#12", want: 12},
		{arg: "default", want: 0},
		{arg: "-3", bad: true},
		{arg: "main", bad: true},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			c := &setParentClient{}
			g := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{Getenv: func(string) string { return "caller" }})
			cmd := g.sessionStackOnCmd()
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"--", strings.Repeat("a", 32), tc.arg})
			err := cmd.Execute()
			if tc.bad {
				if err == nil || c.request != nil {
					t.Fatalf("err = %v, request = %v; want a refusal", err, c.request)
				}
				return
			}
			var got *pb.StackOnRequest
			if got = c.request.GetStackOn(); err != nil || got == nil || got.GetPrNumber() != tc.want || got.GetCallerSessionId() != "caller" {
				t.Fatalf("err = %v, stack_on = %v; want PR %d asked by caller", err, got, tc.want)
			}
		})
	}
}
