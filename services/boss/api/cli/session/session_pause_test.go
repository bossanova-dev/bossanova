package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type automationCommandClient struct {
	Client
	enabled bool
	calls   []string
	err     error
}

func (c *automationCommandClient) PauseSession(_ context.Context, id string) (*pb.Session, error) {
	c.enabled = false
	c.calls = append(c.calls, "pause:"+id)
	return &pb.Session{Id: id, IsAutomationEnabled: c.enabled}, c.err
}
func (c *automationCommandClient) ResumeSession(_ context.Context, id string) (*pb.Session, error) {
	c.enabled = true
	c.calls = append(c.calls, "resume:"+id)
	return &pb.Session{Id: id, IsAutomationEnabled: c.enabled}, c.err
}

func TestSessionAutomation_Sessions_AC291103(t *testing.T) {
	for _, action := range []string{"pause", "resume"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(action+map[bool]string{false: "/text", true: "/json"}[asJSON], func(t *testing.T) {
				c := &automationCommandClient{enabled: true}
				for range 2 {
					cmd := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{}).SessionCmd()
					args := []string{action, trackerTestSessionID}
					if asJSON {
						args = append(args, "--json")
					}
					cmd.SetArgs(args)
					var out bytes.Buffer
					cmd.SetOut(&out)
					if err := cmd.Execute(); err != nil {
						t.Fatal(err)
					}
					if c.enabled != (action == "resume") {
						t.Fatalf("enabled = %v", c.enabled)
					}
					if asJSON {
						var got struct {
							Session struct {
								ID      string `json:"id"`
								Enabled bool   `json:"is_automation_enabled"`
							} `json:"session"`
						}
						if err := json.Unmarshal(out.Bytes(), &got); err != nil {
							t.Fatal(err)
						}
						if got.Session.ID != trackerTestSessionID || got.Session.Enabled != (action == "resume") {
							t.Fatalf("json = %s", out.String())
						}
					} else if !strings.Contains(out.String(), "Automatic repair") || !strings.Contains(out.String(), trackerTestSessionID) {
						t.Fatalf("text = %s", out.String())
					}
				}
				if len(c.calls) != 2 || c.calls[0] != action+":"+trackerTestSessionID {
					t.Fatalf("calls = %v", c.calls)
				}
			})
		}
	}
}

func TestSessionAutomationFailure(t *testing.T) {
	c := &automationCommandClient{err: errors.New("daemon unavailable")}
	cmd := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{}).SessionCmd()
	cmd.SetArgs([]string{"pause", trackerTestSessionID, "--json"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "daemon unavailable") {
		t.Fatalf("error = %v", err)
	}
}
