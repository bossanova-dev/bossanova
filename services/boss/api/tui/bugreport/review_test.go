package bugreport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"connectrpc.com/connect"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type reportReviewSessions struct{ err error }

func (c reportReviewSessions) ListSessions(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, error) {
	return []*pb.Session{{Id: "listed-session", Title: "private-title"}}, c.err
}

func reviewModel(t *testing.T, err error) Model {
	t.Helper()
	m := NewModel(reportReviewSessions{err: err}, context.Background(), nil, ui.ViewHome,
		&pb.Session{Id: "private-current"}, map[string]string{"daemon": "private-status"})
	m.phase = bugReportPhaseCollecting
	updated, _ := m.Update(m.collect()())
	return updated.(Model)
}

func TestReviewStep_DaemonLifecycle_AC288301(t *testing.T) {
	m := reviewModel(t, nil)
	if m.phase != bugReportPhaseReview || len(m.sections) != 7 {
		t.Fatalf("phase=%v, sections=%d", m.phase, len(m.sections))
	}
	for i, section := range m.sections {
		if section.Included != (i == 0) {
			t.Fatalf("%s included=%v", section.Title, section.Included)
		}
		if !strings.Contains(m.View().Content, section.Title) {
			t.Fatalf("missing section %q", section.Title)
		}
	}
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = updated.(Model)
	if !m.sections[1].Included || !strings.Contains(m.View().Content, "private-current") {
		t.Fatalf("selected session not previewed: %s", m.View().Content)
	}
	request := submitReviewedReport(t, m)
	if request.GetContext().GetCurrentSession().GetId() != "private-current" {
		t.Fatalf("selected session absent: %v", request)
	}
	if len(request.Context.Sessions) != 0 || len(request.Context.DaemonStatuses) != 0 || request.Context.BossLogTail != "" || request.Context.BossdLogTail != "" {
		t.Fatalf("excluded context was submitted: %v", request.Context)
	}
}

func TestUnavailableSection_DaemonLifecycle_AC288302(t *testing.T) {
	m := reviewModel(t, errors.New("daemon unavailable"))
	for range 2 {
		updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		m = updated.(Model)
	}
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = updated.(Model)
	if m.sections[2].Included || !strings.Contains(m.View().Content, "unavailable") {
		t.Fatal("failed section can be included or is not explained")
	}
	request := submitReviewedReport(t, m)
	if request.Context.Os == "" || len(request.Context.Sessions) > 0 {
		t.Fatalf("report did not submit available identity: %v", request)
	}
}

func TestReviewStepIgnoresCanceledCollection(t *testing.T) {
	old := NewModel(reportReviewSessions{}, context.Background(), nil, ui.ViewHome,
		&pb.Session{Id: "old-session"}, nil)
	old.phase = bugReportPhaseCollecting
	late := old.collect()()
	updated, _ := old.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	old = updated.(Model)

	for _, phase := range []bugReportPhase{bugReportPhaseEditing, bugReportPhaseCollecting} {
		t.Run(fmt.Sprintf("reopened-phase-%d", phase), func(t *testing.T) {
			fresh := NewModel(reportReviewSessions{}, context.Background(), nil, ui.ViewHome,
				&pb.Session{Id: "new-session"}, nil)
			fresh.phase = phase
			fresh.fd.comment = "new report"
			updated, _ := fresh.Update(late)
			fresh = updated.(Model)
			if fresh.phase != phase || len(fresh.sections) != 0 || fresh.fd.comment != "new report" {
				t.Fatal("canceled report collection replaced the reopened report")
			}
			fresh.phase = bugReportPhaseCollecting
			updated, _ = fresh.Update(fresh.collect()())
			fresh = updated.(Model)
			if fresh.phase != bugReportPhaseReview || !strings.Contains(fresh.sections[1].Text, "new-session") {
				t.Fatal("current report collection was not accepted")
			}
			fresh.sections[1].Included = true
			updated, _ = fresh.Update(late)
			fresh = updated.(Model)
			if !fresh.sections[1].Included || !strings.Contains(fresh.sections[1].Text, "new-session") {
				t.Fatal("late collection replaced the current review selection")
			}
		})
	}
	updated, _ = old.Update(late)
	old = updated.(Model)
	if old.phase != bugReportPhaseCollecting || len(old.sections) != 0 || !old.Cancelled() {
		t.Fatal("canceled modal accepted a late collection")
	}
}

func submitReviewedReport(t *testing.T, m Model) *pb.ReportBugRequest {
	t.Helper()
	requests := make(chan *pb.ReportBugRequest, 1)
	handler := connect.NewUnaryHandler(bossanovav1connect.OrchestratorServiceReportBugProcedure,
		func(_ context.Context, req *connect.Request[pb.ReportBugRequest]) (*connect.Response[pb.ReportBugResponse], error) {
			requests <- req.Msg
			return connect.NewResponse(&pb.ReportBugResponse{ReportId: "accepted"}), nil
		})
	rawRequests := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rawRequests <- body
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("BOSS_REPORT_URL", server.URL)
	m.fd.comment = "user description"
	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.phase != bugReportPhaseSubmitting || cmd == nil {
		t.Fatal("review did not proceed to submission")
	}
	result := m.submit()().(SubmitMsg)
	if result.Err != nil || result.ReportID != "accepted" {
		t.Fatalf("submit result: %+v", result)
	}
	raw := <-rawRequests
	for _, section := range m.sections {
		if !section.Included || section.Err != nil {
			continue
		}
		fragment := strings.TrimSuffix(strings.TrimPrefix(section.Text, "{"), "}")
		if fragment != "" && !bytes.Contains(raw, []byte(fragment)) {
			t.Fatalf("approved JSON fragment %q absent from HTTP body %q", fragment, raw)
		}
	}
	select {
	case req := <-requests:
		if req.Comment != "user description" {
			t.Fatalf("comment = %q", req.Comment)
		}
		return req
	default:
		t.Fatal("server received no report")
		return nil
	}
}
