package apiversion_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/apiversion"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

func TestOrganizationNoteSearch_OlderVersionRejected(t *testing.T) {
	reg := apiversion.DefaultRegistry()
	changes := apiversion.ProductionChanges()
	method := bossanovav1connect.OrchestratorServiceListOrganizationNotesProcedure

	var handlerCalls atomic.Int32
	mux := http.NewServeMux()
	mux.Handle(method, connect.NewUnaryHandler[pb.ListOrganizationNotesRequest, pb.ListOrganizationNotesResponse](
		method,
		func(context.Context, *connect.Request[pb.ListOrganizationNotesRequest]) (*connect.Response[pb.ListOrganizationNotesResponse], error) {
			handlerCalls.Add(1)
			return connect.NewResponse(&pb.ListOrganizationNotesResponse{
				Notes: []*pb.OrganizationNote{{Id: "note-1"}},
			}), nil
		},
		connect.WithInterceptors(apiversion.Interceptor(reg, changes)),
	))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := connect.NewClient[pb.ListOrganizationNotesRequest, pb.ListOrganizationNotesResponse](srv.Client(), srv.URL+method)

	for _, version := range []apiversion.Version{apiversion.Baseline, apiversion.V20261110} {
		t.Run("search/"+version.String(), func(t *testing.T) {
			//nolint:staticcheck // Exercising deprecated search field from older client pin.
			req := connect.NewRequest(&pb.ListOrganizationNotesRequest{
				OrganizationId: "org-1",
				Search:         proto.String("secret"),
			})
			req.Header().Set(apiversion.HeaderName, version.String())

			resp, err := client.CallUnary(t.Context(), req)
			if resp != nil {
				t.Fatalf("resp = %v, want nil", resp)
			}
			if got := connect.CodeOf(err); got != connect.CodeFailedPrecondition {
				t.Fatalf("code = %v, want FailedPrecondition (err=%v)", got, err)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "update boss") {
				t.Errorf("error %q should advise updating boss", err.Error())
			}
		})

		t.Run("plaintext-tags/"+version.String(), func(t *testing.T) {
			req := connect.NewRequest(&pb.ListOrganizationNotesRequest{
				OrganizationId: "org-1",
				Tags:           []string{"infra"},
			})
			req.Header().Set(apiversion.HeaderName, version.String())

			resp, err := client.CallUnary(t.Context(), req)
			if resp != nil {
				t.Fatalf("resp = %v, want nil", resp)
			}
			if got := connect.CodeOf(err); got != connect.CodeFailedPrecondition {
				t.Fatalf("code = %v, want FailedPrecondition (err=%v)", got, err)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "update boss") {
				t.Errorf("error %q should advise updating boss", err.Error())
			}
		})

		t.Run("unfiltered-allowed/"+version.String(), func(t *testing.T) {
			before := handlerCalls.Load()
			//nolint:staticcheck // Exercising blank deprecated search field from older client pin.
			req := connect.NewRequest(&pb.ListOrganizationNotesRequest{
				OrganizationId: "org-1",
				Search:         proto.String("   "),
				Tags:           []string{"  "},
			})
			req.Header().Set(apiversion.HeaderName, version.String())

			if _, err := client.CallUnary(t.Context(), req); err != nil {
				t.Fatalf("unfiltered list at %s failed: %v", version, err)
			}
			if handlerCalls.Load() != before+1 {
				t.Fatal("handler was not called for unfiltered list")
			}
		})
	}

	t.Run("current-version-passes-to-handler", func(t *testing.T) {
		before := handlerCalls.Load()
		req := connect.NewRequest(&pb.ListOrganizationNotesRequest{
			OrganizationId: "org-1",
			Tags:           []string{"369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821"},
		})
		req.Header().Set(apiversion.HeaderName, reg.Current().String())

		if _, err := client.CallUnary(t.Context(), req); err != nil {
			t.Fatalf("current-version tag-hash list failed: %v", err)
		}
		if handlerCalls.Load() != before+1 {
			t.Fatal("handler was not called at current version")
		}
	})

	t.Run("inner-authz-error-not-masked-on-older-pin", func(t *testing.T) {
		var innerHandlerCalls atomic.Int32
		denyAuthz := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New("device not approved"))
			}
		})
		authMux := http.NewServeMux()
		authMux.Handle(method, connect.NewUnaryHandler[pb.ListOrganizationNotesRequest, pb.ListOrganizationNotesResponse](
			method,
			func(context.Context, *connect.Request[pb.ListOrganizationNotesRequest]) (*connect.Response[pb.ListOrganizationNotesResponse], error) {
				innerHandlerCalls.Add(1)
				return connect.NewResponse(&pb.ListOrganizationNotesResponse{}), nil
			},
			connect.WithInterceptors(apiversion.Interceptor(reg, changes), denyAuthz),
		))
		authSrv := httptest.NewServer(authMux)
		t.Cleanup(authSrv.Close)
		authClient := connect.NewClient[pb.ListOrganizationNotesRequest, pb.ListOrganizationNotesResponse](authSrv.Client(), authSrv.URL+method)

		for _, tc := range []struct {
			name string
			msg  *pb.ListOrganizationNotesRequest
		}{
			//nolint:staticcheck // Exercising deprecated search field from older client pin.
			{name: "search", msg: &pb.ListOrganizationNotesRequest{OrganizationId: "org-1", Search: proto.String("secret")}},
			{name: "tags", msg: &pb.ListOrganizationNotesRequest{OrganizationId: "org-1", Tags: []string{"infra"}}},
		} {
			for _, version := range []apiversion.Version{apiversion.Baseline, apiversion.V20261110} {
				req := connect.NewRequest(tc.msg)
				req.Header().Set(apiversion.HeaderName, version.String())
				_, err := authClient.CallUnary(t.Context(), req)
				if got := connect.CodeOf(err); got != connect.CodePermissionDenied {
					t.Fatalf("%s/%s: code = %v, want PermissionDenied (err=%v)", tc.name, version, got, err)
				}
			}
		}
		if innerHandlerCalls.Load() != 0 {
			t.Fatalf("handler called %d times despite authz refusal", innerHandlerCalls.Load())
		}
	})
}

func TestSealedOrganizationNotesChange_ResponseDownconvert(t *testing.T) {
	changes := apiversion.ProductionChanges()
	current := apiversion.DefaultRegistry().Current()
	hash := "369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821"

	sealedNote := func() *pb.OrganizationNote {
		return &pb.OrganizationNote{
			Id:             "note-1",
			OrganizationId: "org-1",
			AuthorUserId:   "user-1",
			Origin:         pb.OrganizationNoteOrigin_ORGANIZATION_NOTE_ORIGIN_API,
			Body:           "stray-body",
			Tags:           []string{"stray-tag"},
			SealedBody:     &pb.SealedBody{Ciphertext: []byte("ct")},
			TagHashes:      []string{hash},
		}
	}

	cases := []struct {
		name      string
		procedure string
		makeMsg   func(*pb.OrganizationNote) any
		getNote   func(any) *pb.OrganizationNote
	}{
		{
			name:      "CreateOrganizationNote",
			procedure: bossanovav1connect.OrchestratorServiceCreateOrganizationNoteProcedure,
			makeMsg:   func(n *pb.OrganizationNote) any { return &pb.CreateOrganizationNoteResponse{Note: n} },
			getNote:   func(m any) *pb.OrganizationNote { return m.(*pb.CreateOrganizationNoteResponse).GetNote() },
		},
		{
			name:      "GetOrganizationNote",
			procedure: bossanovav1connect.OrchestratorServiceGetOrganizationNoteProcedure,
			makeMsg:   func(n *pb.OrganizationNote) any { return &pb.GetOrganizationNoteResponse{Note: n} },
			getNote:   func(m any) *pb.OrganizationNote { return m.(*pb.GetOrganizationNoteResponse).GetNote() },
		},
		{
			name:      "ListOrganizationNotes",
			procedure: bossanovav1connect.OrchestratorServiceListOrganizationNotesProcedure,
			makeMsg: func(n *pb.OrganizationNote) any {
				return &pb.ListOrganizationNotesResponse{Notes: []*pb.OrganizationNote{n}}
			},
			getNote: func(m any) *pb.OrganizationNote { return m.(*pb.ListOrganizationNotesResponse).GetNotes()[0] },
		},
		{
			name:      "UpdateOrganizationNote",
			procedure: bossanovav1connect.OrchestratorServiceUpdateOrganizationNoteProcedure,
			makeMsg:   func(n *pb.OrganizationNote) any { return &pb.UpdateOrganizationNoteResponse{Note: n} },
			getNote:   func(m any) *pb.OrganizationNote { return m.(*pb.UpdateOrganizationNoteResponse).GetNote() },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []apiversion.Version{apiversion.V20261110, current} {
				msg := tc.makeMsg(sealedNote())
				changes.Apply(tc.procedure, msg, version)
				got := tc.getNote(msg)
				if got.GetId() != "note-1" || got.GetOrganizationId() != "org-1" || got.GetAuthorUserId() != "user-1" {
					t.Fatalf("version %s lost header fields: %v", version, got)
				}
				if version == current {
					if got.GetSealedBody() == nil || len(got.GetTagHashes()) != 1 {
						t.Fatalf("current version stripped sealed fields: %v", got)
					}
				} else {
					if got.GetSealedBody() != nil || len(got.GetTagHashes()) != 0 || got.GetBody() != "" || len(got.GetTags()) != 0 {
						t.Fatalf("version %s kept sealed or body fields: %v", version, got)
					}
				}
			}

			plain := &pb.OrganizationNote{Id: "note-plain", OrganizationId: "org-1", Body: "plain body", Tags: []string{"ops"}}
			msg := tc.makeMsg(plain)
			changes.Apply(tc.procedure, msg, apiversion.V20261110)
			got := tc.getNote(msg)
			if got.GetBody() != "plain body" || len(got.GetTags()) != 1 || got.GetTags()[0] != "ops" {
				t.Fatalf("legacy plaintext note mutated: %v", got)
			}
		})
	}
}
