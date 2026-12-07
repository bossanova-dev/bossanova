package main

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
)

type leaseOrganizationRPC struct {
	token           string
	err             error
	mapping         *pb.RepoOrganizationMapping
	organization    *pb.Organization
	organizationErr error
}

func (c *leaseOrganizationRPC) GetRepoOrganization(_ context.Context, req *connect.Request[pb.GetRepoOrganizationRequest]) (*connect.Response[pb.GetRepoOrganizationResponse], error) {
	if req.Msg.RepoOriginUrl != "https://github.com/example/repo" || req.Header().Get("Authorization") != "Bearer "+c.token {
		return nil, errors.New("incorrect repository identity or user authorization")
	}
	return connect.NewResponse(&pb.GetRepoOrganizationResponse{Mapping: c.mapping}), c.err
}

func (c *leaseOrganizationRPC) GetOrganization(_ context.Context, req *connect.Request[pb.GetOrganizationRequest]) (*connect.Response[pb.GetOrganizationResponse], error) {
	if req.Msg.OrganizationId != c.mapping.OrganizationId || req.Header().Get("Authorization") != "Bearer "+c.token {
		return nil, errors.New("incorrect organization identity or user authorization")
	}
	return connect.NewResponse(&pb.GetOrganizationResponse{Organization: c.organization}), c.organizationErr
}

func TestLeaseOrganizationResolver(t *testing.T) {
	client := &leaseOrganizationRPC{token: "first", mapping: &pb.RepoOrganizationMapping{OrganizationId: "org"}, organization: &pb.Organization{Id: "org"}}
	owner := deviceroster.Scope{UserID: "user", AccountScope: "account"}
	resolve := leaseKeyScopeResolver(client, func() string { return client.token }, func() deviceroster.Scope { return owner })
	orgKey := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org", Version: 1}
	userKey := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}
	if ref, err := resolve(t.Context(), "git@github.com:example/repo.git"); err != nil || ref != orgKey {
		t.Fatalf("resolve = %v, %v", ref, err)
	}
	client.token = "rotated"
	if ref, err := resolve(t.Context(), "https://github.com/example/repo.git"); err != nil || ref != orgKey {
		t.Fatalf("rotated token resolve = %v, %v", ref, err)
	}
	client.organization.IsPersonal = true
	client.organization.PersonalUserId = &owner.UserID
	if ref, err := resolve(t.Context(), "https://github.com/example/repo"); err != nil || ref != userKey {
		t.Fatalf("personal organization resolve = %v, %v", ref, err)
	}
	client.organizationErr = errors.New("organization unavailable")
	if _, err := resolve(t.Context(), "https://github.com/example/repo"); !errors.Is(err, client.organizationErr) {
		t.Fatalf("organization error = %v", err)
	}
	client.organizationErr = nil
	client.organization = nil
	if _, err := resolve(t.Context(), "https://github.com/example/repo"); err == nil {
		t.Fatal("missing organization silently resolved to a personal key")
	}
	client.mapping = nil
	if ref, err := resolve(t.Context(), "https://github.com/example/repo"); err != nil || ref != userKey {
		t.Fatalf("unmapped resolve = %v, %v", ref, err)
	}
	client.err = errors.New("offline")
	if _, err := resolve(t.Context(), "https://github.com/example/repo"); !errors.Is(err, client.err) {
		t.Fatalf("resolver error = %v", err)
	}
	if ref, err := resolve(t.Context(), ""); err != nil || ref != userKey {
		t.Fatalf("local repo resolve = %v, %v", ref, err)
	}
	owner.UserID = "next-user"
	userKey.ScopeID = owner.UserID
	if ref, err := resolve(t.Context(), ""); err != nil || ref != userKey {
		t.Fatalf("updated owner resolve = %v, %v", ref, err)
	}
	owner.UserID = ""
	if _, err := resolve(t.Context(), ""); err == nil {
		t.Fatal("missing owner silently resolved without a user key scope")
	}
}

func TestLeaseOrganizationResolverPersonalMembers(t *testing.T) {
	personalOwner := "personal-owner"
	client := &leaseOrganizationRPC{
		token:        "token",
		mapping:      &pb.RepoOrganizationMapping{OrganizationId: "personal-org"},
		organization: &pb.Organization{Id: "personal-org", IsPersonal: true, PersonalUserId: &personalOwner},
	}
	want := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: personalOwner, Version: 1}
	for _, caller := range []string{personalOwner, "invited-co-owner"} {
		t.Run(caller, func(t *testing.T) {
			resolve := leaseKeyScopeResolver(client, func() string { return client.token }, func() deviceroster.Scope { return deviceroster.Scope{UserID: caller} })
			if ref, err := resolve(t.Context(), "https://github.com/example/repo"); err != nil || ref != want {
				t.Fatalf("personal organization member scope = %v, %v; want %v", ref, err, want)
			}
		})
	}
	client.organization.PersonalUserId = nil
	resolve := leaseKeyScopeResolver(client, func() string { return client.token }, func() deviceroster.Scope { return deviceroster.Scope{UserID: "invited-co-owner"} })
	if _, err := resolve(t.Context(), "https://github.com/example/repo"); err == nil {
		t.Fatal("unresolved personal organization owner selected the caller key")
	}
}
