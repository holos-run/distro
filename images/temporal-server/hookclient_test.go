package main

import (
	"encoding/base64"
	"errors"
	"testing"

	"go.temporal.io/server/common/api"
	"go.temporal.io/server/common/authorization"
)

// hook holds write on the render worker's namespace, as the hook's group
// gives it, and was issued to the hook's client.
func hook() *authorization.Claims {
	return &authorization.Claims{
		Subject:    "service-account-temporal-hook-seabank-render",
		AuthType:   "jwt",
		Namespaces: map[string]authorization.Role{"seabank-render": authorization.RoleWriter},
		Extensions: &tokenClient{ID: "temporal-hook-seabank-render"},
	}
}

// worker is the render worker's own client, with worker and write.
func worker() *authorization.Claims {
	return &authorization.Claims{
		Subject:    "service-account-temporal-worker-seabank-render",
		AuthType:   "jwt",
		Namespaces: map[string]authorization.Role{"seabank-render": authorization.RoleWorker | authorization.RoleWriter},
		Extensions: &tokenClient{ID: "temporal-worker-seabank-render"},
	}
}

func decide(t *testing.T, c *authorization.Claims, name, ns string) authorization.Decision {
	t.Helper()
	return authorize(t, c, &authorization.CallTarget{APIName: name, Namespace: ns}).Decision
}

func TestSignalOnlyClient(t *testing.T) {
	if d := decide(t, hook(), wf+"SignalWithStartWorkflowExecution", "seabank-render"); d != authorization.DecisionAllow {
		t.Errorf("SignalWithStartWorkflowExecution: %v, want allow", d)
	}
	if d := decide(t, hook(), wf+"GetSystemInfo", ""); d != authorization.DecisionAllow {
		t.Errorf("GetSystemInfo: %v, want allow", d)
	}
	// Its write role is on one namespace alone.
	if d := decide(t, hook(), wf+"SignalWithStartWorkflowExecution", "temporal-smoke"); d != authorization.DecisionDeny {
		t.Errorf("SignalWithStart in another namespace: %v, want deny", d)
	}
	for _, name := range []string{
		wf + "PollWorkflowTaskQueue",
		wf + "PollActivityTaskQueue",
		wf + "RespondWorkflowTaskCompleted",
		wf + "RespondActivityTaskCompleted",
		wf + "StartWorkflowExecution",
		wf + "SignalWorkflowExecution",
		wf + "TerminateWorkflowExecution",
		wf + "RequestCancelWorkflowExecution",
		wf + "ResetWorkflowExecution",
		wf + "DeleteWorkflowExecution",
		wf + "UpdateSchedule",
		wf + "DeleteSchedule",
		wf + "CreateSchedule",
		wf + "PatchSchedule",
		wf + "DescribeWorkflowExecution",
		wf + "GetWorkflowExecutionHistory",
		wf + "ListWorkflowExecutions",
		wf + "QueryWorkflow",
		wf + "ListNamespaces",
	} {
		if d := decide(t, hook(), name, "seabank-render"); d != authorization.DecisionDeny {
			t.Errorf("%s: %v, want deny", name, d)
		}
		// Every one of them the default allows a write role, or the member
		// rule a reader, so the deny is restrict's.
	}
	// The worker's client keeps its roles.
	for _, name := range []string{wf + "PollWorkflowTaskQueue", wf + "TerminateWorkflowExecution", wf + "UpdateSchedule"} {
		if d := decide(t, worker(), name, "seabank-render"); d != authorization.DecisionAllow {
			t.Errorf("worker %s: %v, want allow", name, d)
		}
	}
	// So does a token with no client recorded.
	c := hook()
	c.Extensions = nil
	if d := decide(t, c, wf+"TerminateWorkflowExecution", "seabank-render"); d != authorization.DecisionAllow {
		t.Errorf("no client: %v, want the default's allow", d)
	}
}

// TestSignalOnlyAPIs holds the allowlist to namespace-scoped calls.
func TestSignalOnlyAPIs(t *testing.T) {
	for name := range signalOnlyAPIs {
		if md := api.GetMethodMetadata(name); md.Scope != api.ScopeNamespace {
			t.Errorf("%s is scope %v, want ScopeNamespace", name, md.Scope)
		}
	}
}

type fakeMapper struct {
	claims *authorization.Claims
	err    error
}

func (f fakeMapper) GetClaims(*authorization.AuthInfo) (*authorization.Claims, error) {
	return f.claims, f.err
}

func jwtWith(payload string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return "Bearer " + enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(payload)) + ".c2ln"
}

func TestClientClaimMapper(t *testing.T) {
	m := newClientClaimMapper(fakeMapper{claims: &authorization.Claims{Subject: "s"}})
	c, err := m.GetClaims(&authorization.AuthInfo{AuthToken: jwtWith(`{"azp":"temporal-hook-seabank-render","sub":"s"}`)})
	if err != nil || clientOf(c) != "temporal-hook-seabank-render" {
		t.Errorf("azp: %+v, %v", c, err)
	}
	for name, tok := range map[string]string{
		"no azp":    jwtWith(`{"sub":"s"}`),
		"not a jwt": "Bearer opaque",
		"bad json":  jwtWith(`{`),
		"empty":     "",
	} {
		c, err := newClientClaimMapper(fakeMapper{claims: &authorization.Claims{Subject: "s"}}).GetClaims(&authorization.AuthInfo{AuthToken: tok})
		if err != nil || clientOf(c) != "" {
			t.Errorf("%s: %+v, %v", name, c, err)
		}
	}
	// A token the wrapped mapper refuses stays refused.
	refused := errors.New("bad signature")
	if _, err := newClientClaimMapper(fakeMapper{err: refused}).GetClaims(&authorization.AuthInfo{AuthToken: jwtWith(`{"azp":"temporal-hook-x"}`)}); !errors.Is(err, refused) {
		t.Errorf("refused token: %v", err)
	}
	if !newClientClaimMapper(fakeMapper{}).(authorization.ClaimMapperWithAuthInfoRequired).AuthInfoRequired() {
		t.Error("AuthInfoRequired is false")
	}
}
