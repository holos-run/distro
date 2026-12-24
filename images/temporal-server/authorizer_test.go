package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"go.temporal.io/server/common/api"
	"go.temporal.io/server/common/authorization"
	"go.temporal.io/server/common/headers"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

const (
	wf = api.WorkflowServicePrefix
	op = api.OperatorServicePrefix
)

// member holds one namespace's read role and nothing else, as a person in a
// claim's viewers holds temporal-smoke:read.
func member() *authorization.Claims {
	return &authorization.Claims{
		Subject:    "member",
		AuthType:   "jwt",
		Namespaces: map[string]authorization.Role{"temporal-smoke": authorization.RoleReader},
	}
}

func authorize(t *testing.T, claims *authorization.Claims, target *authorization.CallTarget) authorization.Result {
	t.Helper()
	res, err := newMemberAuthorizer(authorization.NewDefaultAuthorizer()).Authorize(context.Background(), claims, target)
	if err != nil {
		t.Fatalf("Authorize(%s): %v", target.APIName, err)
	}
	return res
}

// TestAllowlistIsClusterRead holds memberClusterReads to what it is meant to
// be at the pinned server: cluster-scoped, read-only APIs that the default
// authorizer refuses a member. A bump that moves one fails here.
func TestAllowlistIsClusterRead(t *testing.T) {
	if len(memberClusterReads) != 2 {
		t.Errorf("memberClusterReads has %d APIs, want ListNamespaces and GetClusterInfo", len(memberClusterReads))
	}
	for name := range memberClusterReads {
		md := api.GetMethodMetadata(name)
		if md.Scope != api.ScopeCluster || md.Access != api.AccessReadOnly {
			t.Errorf("%s is scope %v access %v, want ScopeCluster AccessReadOnly", name, md.Scope, md.Access)
		}
		if authorization.IsHealthCheckAPI(name) {
			t.Errorf("%s is a health check the default always allows; drop it", name)
		}
		res, err := authorization.NewDefaultAuthorizer().Authorize(context.Background(), member(), &authorization.CallTarget{APIName: name})
		if err != nil || res.Decision != authorization.DecisionDeny {
			t.Errorf("the default authorizer gives a member %v, %v for %s; want deny", res.Decision, err, name)
		}
	}
}

func TestMemberMayCallAllowlist(t *testing.T) {
	for _, name := range []string{wf + "ListNamespaces", wf + "GetClusterInfo"} {
		res := authorize(t, member(), &authorization.CallTarget{APIName: name})
		if res.Decision != authorization.DecisionAllow {
			t.Errorf("member denied %s", name)
			continue
		}
		if res.Principal == nil || res.Principal.GetName() != "member" || res.Principal.GetType() != "jwt" {
			t.Errorf("%s: principal %v, want jwt member", name, res.Principal)
		}
	}
	// GetSystemInfo is the default's: a health check, allowed to anyone.
	for _, claims := range []*authorization.Claims{nil, member()} {
		if res := authorize(t, claims, &authorization.CallTarget{APIName: wf + "GetSystemInfo"}); res.Decision != authorization.DecisionAllow {
			t.Errorf("GetSystemInfo denied to %v", claims)
		}
	}
}

func TestMemberRoles(t *testing.T) {
	for _, tc := range []struct {
		role authorization.Role
		want authorization.Decision
	}{
		{authorization.RoleWorker, authorization.DecisionDeny},
		{authorization.RoleReader, authorization.DecisionAllow},
		{authorization.RoleWorker | authorization.RoleWriter, authorization.DecisionAllow},
		{authorization.RoleAdmin, authorization.DecisionAllow},
		{authorization.RoleUndefined, authorization.DecisionDeny},
	} {
		claims := &authorization.Claims{AuthType: "jwt", Subject: "s", Namespaces: map[string]authorization.Role{"a": tc.role}}
		if got := authorize(t, claims, &authorization.CallTarget{APIName: wf + "ListNamespaces"}).Decision; got != tc.want {
			t.Errorf("role %b: ListNamespaces %v, want %v", tc.role, got, tc.want)
		}
	}
}

func TestMemberStillDenied(t *testing.T) {
	for _, target := range []*authorization.CallTarget{
		// Cluster-scoped, but not read-only or not on the list.
		{APIName: wf + "GetSearchAttributes"},
		{APIName: op + "ListClusters"},
		{APIName: op + "ListNexusEndpoints"},
		{APIName: op + "GetNexusEndpoint"},
		{APIName: op + "CreateNexusEndpoint"},
		{APIName: op + "AddOrUpdateRemoteCluster"},
		{APIName: api.AdminServicePrefix + "DescribeCluster"},
		// Namespace-scoped writes and admin on the member's own namespace.
		{APIName: wf + "StartWorkflowExecution", Namespace: "temporal-smoke"},
		{APIName: wf + "UpdateNamespace", Namespace: "temporal-smoke"},
		{APIName: wf + "RegisterNamespace", Namespace: "new"},
		{APIName: op + "DeleteNamespace", Namespace: "temporal-smoke"},
		// Another namespace's reads.
		{APIName: wf + "DescribeNamespace", Namespace: "other"},
		{APIName: wf + "ListWorkflowExecutions", Namespace: "other"},
		{APIName: wf + "ListWorkflowExecutions", Namespace: "temporal-system"},
		// Near misses of an allowed name: matched exactly.
		{APIName: "ListNamespaces"},
		{APIName: wf + "ListNamespaces/"},
		{APIName: "/temporal.api.workflowservice.v2.WorkflowService/ListNamespaces"},
		{APIName: op + "ListNamespaces"},
	} {
		if res := authorize(t, member(), target); res.Decision != authorization.DecisionDeny {
			t.Errorf("member allowed %s in %q", target.APIName, target.Namespace)
		}
	}
	// The member's own namespace reads stay the default's allow.
	if res := authorize(t, member(), &authorization.CallTarget{APIName: wf + "ListWorkflowExecutions", Namespace: "temporal-smoke"}); res.Decision != authorization.DecisionAllow {
		t.Error("member denied ListWorkflowExecutions in its own namespace")
	}
}

func TestNoNamespaceRoleDenied(t *testing.T) {
	for name, claims := range map[string]*authorization.Claims{
		"nil":          nil,
		"empty":        {},
		"subject only": {Subject: "s", AuthType: "jwt"},
		"empty map":    {Subject: "s", Namespaces: map[string]authorization.Role{}},
		"worker only":  {Subject: "s", Namespaces: map[string]authorization.Role{"a": authorization.RoleWorker}},
	} {
		for api := range memberClusterReads {
			if res := authorize(t, claims, &authorization.CallTarget{APIName: api}); res.Decision != authorization.DecisionDeny {
				t.Errorf("%s claims allowed %s", name, api)
			}
		}
	}
	// A nil target is refused, not a panic.
	res, err := newMemberAuthorizer(denyAll{}).Authorize(context.Background(), member(), nil)
	if err != nil || res.Decision != authorization.DecisionDeny {
		t.Errorf("nil target: %v, %v", res.Decision, err)
	}
}

// TestSystemReaderKeepsDefault checks the system read role, which the
// platform's owners hold as temporal-system:read, gets exactly the default's
// decisions.
func TestSystemReaderKeepsDefault(t *testing.T) {
	owner := &authorization.Claims{Subject: "owner", AuthType: "jwt", System: authorization.RoleReader}
	def := authorization.NewDefaultAuthorizer()
	for _, target := range []*authorization.CallTarget{
		{APIName: wf + "ListNamespaces"},
		{APIName: wf + "GetClusterInfo"},
		{APIName: wf + "GetSearchAttributes"},
		{APIName: wf + "GetSystemInfo"},
		{APIName: healthpb.Health_Check_FullMethodName},
		{APIName: wf + "DescribeNamespace", Namespace: "any"},
		{APIName: wf + "ListWorkflowExecutions", Namespace: "any"},
		{APIName: wf + "StartWorkflowExecution", Namespace: "any"},
		{APIName: wf + "RegisterNamespace", Namespace: "check"},
		{APIName: op + "ListClusters"},
	} {
		want, err := def.Authorize(context.Background(), owner, target)
		if err != nil {
			t.Fatal(err)
		}
		got := authorize(t, owner, target)
		if got.Decision != want.Decision || got.Principal.GetName() != want.Principal.GetName() {
			t.Errorf("%s: got %v %v, default %v %v", target.APIName, got.Decision, got.Principal, want.Decision, want.Principal)
		}
	}
}

func TestHealthCheckAllowed(t *testing.T) {
	for _, claims := range []*authorization.Claims{nil, {}, member()} {
		if res := authorize(t, claims, &authorization.CallTarget{APIName: healthpb.Health_Check_FullMethodName}); res.Decision != authorization.DecisionAllow {
			t.Errorf("health check denied to %v", claims)
		}
	}
}

type denyAll struct{}

func (denyAll) Authorize(context.Context, *authorization.Claims, *authorization.CallTarget) (authorization.Result, error) {
	return authorization.Result{Decision: authorization.DecisionDeny, Reason: "no"}, nil
}

type failing struct{}

func (failing) Authorize(context.Context, *authorization.Claims, *authorization.CallTarget) (authorization.Result, error) {
	return authorization.Result{}, errors.New("boom")
}

// TestWrappedDecisions checks the wrapper keeps the wrapped authorizer's
// error, and its refusal with its reason for anything it does not allow.
func TestWrappedDecisions(t *testing.T) {
	ctx := context.Background()
	if _, err := newMemberAuthorizer(failing{}).Authorize(ctx, member(), &authorization.CallTarget{APIName: wf + "ListNamespaces"}); err == nil {
		t.Error("the wrapped authorizer's error was dropped")
	}
	res, err := newMemberAuthorizer(denyAll{}).Authorize(ctx, member(), &authorization.CallTarget{APIName: wf + "StartWorkflowExecution", Namespace: "temporal-smoke"})
	if err != nil || res.Decision != authorization.DecisionDeny || res.Reason != "no" {
		t.Errorf("refusal changed: %+v, %v", res, err)
	}
	// The noop authorizer allows everything, wrapped or not.
	if res, _ := newMemberAuthorizer(authorization.NewNoopAuthorizer()).Authorize(ctx, nil, &authorization.CallTarget{APIName: op + "ListClusters"}); res.Decision != authorization.DecisionAllow {
		t.Error("wrapped noop authorizer denied")
	}
}

// TestVersion holds VERSION's upstream part to the server this module builds,
// so a bump of go.temporal.io/server cannot publish under the old version.
// cmd/publish-images checks the Dockerfile's base tag against it too.
func TestVersion(t *testing.T) {
	raw, err := os.ReadFile("VERSION")
	if err != nil {
		t.Fatal(err)
	}
	v := strings.TrimSpace(string(raw))
	upstream, n, ok := strings.Cut(v, "-holos.")
	if !ok || n == "" || strings.Trim(n, "0123456789") != "" || n[0] == '0' {
		t.Fatalf("VERSION %q is not <upstream>-holos.<n>", v)
	}
	if upstream != headers.ServerVersion {
		t.Errorf("VERSION %q is for %s, but go.mod builds server %s", v, upstream, headers.ServerVersion)
	}
}
