package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/server/common/api"
	"go.temporal.io/server/common/authorization"
)

// memberClusterReads are the cluster-scoped, read-only APIs a member may call
// with a namespace role and no system role. They are the ones temporalio/ui
// 2.58.1 calls before it shows a namespace, in routes/(app)/+layout.ts:
// ListNamespaces (fetchNamespaces, GET /api/v1/namespaces) and GetClusterInfo
// (fetchCluster, GET /api/v1/cluster-info). Its third, GetSystemInfo
// (fetchSystemInfo), is a health check the default authorizer always allows
// (common/authorization/frontend_api.go). Every other call the UI makes for a
// namespace's workflows is namespace-scoped, search attributes included:
// GET /api/v1/namespaces/{namespace}/search-attributes is OperatorService's
// ListSearchAttributes, not WorkflowService's cluster-scoped
// GetSearchAttributes, which is left out.
//
// Each is a full method name as the frontend's interceptor passes it in
// CallTarget.APIName, info.FullMethod, and matches exactly. A name whose scope
// or access changes in a later server release fails the tests rather than
// widening what a member may do.
var memberClusterReads = map[string]bool{
	api.WorkflowServicePrefix + "ListNamespaces": true,
	api.WorkflowServicePrefix + "GetClusterInfo": true,
}

// memberAuthorizer is the frontend's Authorizer: the one the configuration
// names, Temporal's default on the platform, and one more allow. Temporal's
// default authorizer checks a cluster-scoped API against the system role
// alone, so a person who holds only namespace roles, such as
// temporal-smoke:read, is refused the calls the web UI starts with and cannot
// open it at all. memberAuthorizer lets such a person make those calls, and
// nothing else the default refuses.
type memberAuthorizer struct {
	next authorization.Authorizer
}

var _ authorization.Authorizer = (*memberAuthorizer)(nil)

// newMemberAuthorizer wraps next, the Authorizer upstream's main builds from
// the configuration.
func newMemberAuthorizer(next authorization.Authorizer) authorization.Authorizer {
	return &memberAuthorizer{next: next}
}

// Authorize returns next's decision whenever next allows the call or fails.
// When next refuses, it allows a call to one of memberClusterReads by claims
// that hold the reader role, or more, in at least one namespace, with the
// principal the default authorizer sets on an allow. Every other refusal
// stands.
//
// First, a signal-only client (restrict) is denied every call but a health
// check and signal-with-start, whatever its roles.
func (a *memberAuthorizer) Authorize(ctx context.Context, claims *authorization.Claims, target *authorization.CallTarget) (authorization.Result, error) {
	if res, ok := restrict(claims, target); ok {
		return res, nil
	}
	result, err := a.next.Authorize(ctx, claims, target)
	if err != nil || result.Decision == authorization.DecisionAllow {
		return result, err
	}
	if claims == nil || target == nil || !memberClusterReads[target.APIName] || !namespaceReader(claims) {
		return result, nil
	}
	return authorization.Result{
		Decision:  authorization.DecisionAllow,
		Principal: &commonpb.Principal{Type: claims.AuthType, Name: claims.Subject},
	}, nil
}

// realmAuthType is the type upstream's JWT mapper gives its claims.
const realmAuthType = "jwt"

// namespaceReader reports whether claims hold the reader role, or more, in
// some namespace, compared as the default authorizer compares a role with the
// one an API requires. Only a token of the realm counts, whose claims have
// upstream's type: a worker or an app of another issuer (issuerClaimMapper) has
// no web UI to open, and need not see every project's namespace.
func namespaceReader(claims *authorization.Claims) bool {
	if claims.AuthType != realmAuthType {
		return false
	}
	for _, role := range claims.Namespaces {
		if role >= authorization.RoleReader {
			return true
		}
	}
	return false
}

// signalOnlyClientPrefix names the Keycloak clients whose tokens may only
// signal-with-start: the render worker's push webhook,
// temporal-hook-<namespace> (RenderWorker.hook, components/render-worker.cue).
// No claim's client and none of the platform's other clients begins with it:
// theirs are project-, temporal-worker-, temporal and temporal-ui.
const signalOnlyClientPrefix = "temporal-hook-"

// signalOnlyAPIs are the calls a signal-only client may make, beside the
// health checks the default authorizer always allows (GetSystemInfo, which
// the SDK's Dial calls, among them). Each still needs the role the default
// requires, write on the namespace.
var signalOnlyAPIs = map[string]bool{
	api.WorkflowServicePrefix + "SignalWithStartWorkflowExecution": true,
}

// tokenClient is what clientClaimMapper adds to the claims, in Extensions:
// the client the access token was issued to, its azp.
type tokenClient struct {
	ID string
}

// clientOf is the client in claims' Extensions, or empty.
func clientOf(claims *authorization.Claims) string {
	if claims == nil {
		return ""
	}
	if c, ok := claims.Extensions.(*tokenClient); ok && c != nil {
		return c.ID
	}
	return ""
}

// restrict is the decision for a signal-only client: next's own for a
// health check or one of signalOnlyAPIs, a deny for anything else, so its
// namespace role, write, opens nothing else: no poll, no task completion, no
// cancel, terminate or reset, no schedule change, no read of histories.
func restrict(claims *authorization.Claims, target *authorization.CallTarget) (authorization.Result, bool) {
	if !strings.HasPrefix(clientOf(claims), signalOnlyClientPrefix) || target == nil {
		return authorization.Result{}, false
	}
	if authorization.IsHealthCheckAPI(target.APIName) || signalOnlyAPIs[target.APIName] {
		return authorization.Result{}, false
	}
	return authorization.Result{Decision: authorization.DecisionDeny}, true
}

// clientClaimMapper wraps the configured ClaimMapper, upstream's default JWT
// mapper. Once that mapper has checked the token and mapped its claims, it
// reads the token's azp, the client it was issued to, into the claims'
// Extensions, which the default mapper leaves empty, so that the authorizer
// can tell the signal-only client apart. It reads only a token the wrapped
// mapper accepted, so it trusts no field the signature does not cover.
type clientClaimMapper struct {
	next authorization.ClaimMapper
}

var _ authorization.ClaimMapper = (*clientClaimMapper)(nil)
var _ authorization.ClaimMapperWithAuthInfoRequired = (*clientClaimMapper)(nil)

func newClientClaimMapper(next authorization.ClaimMapper) authorization.ClaimMapper {
	return &clientClaimMapper{next: next}
}

func (m *clientClaimMapper) GetClaims(authInfo *authorization.AuthInfo) (*authorization.Claims, error) {
	claims, err := m.next.GetClaims(authInfo)
	if err != nil || claims == nil || authInfo == nil || claims.Extensions != nil {
		return claims, err
	}
	if azp := tokenAZP(authInfo.AuthToken); azp != "" {
		claims.Extensions = &tokenClient{ID: azp}
	}
	return claims, nil
}

// AuthInfoRequired is the wrapped mapper's, true unless it says otherwise,
// as the interceptor assumes for a mapper that does not say.
func (m *clientClaimMapper) AuthInfoRequired() bool {
	if r, ok := m.next.(authorization.ClaimMapperWithAuthInfoRequired); ok {
		return r.AuthInfoRequired()
	}
	return true
}

// tokenAZP is the azp claim of a bearer JWT, or empty: its payload decoded,
// with no check of its own, since the wrapped mapper checked it.
func tokenAZP(header string) string {
	tok := strings.TrimSpace(header)
	if len(tok) > 7 && strings.EqualFold(tok[:7], "bearer ") {
		tok = strings.TrimSpace(tok[7:])
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var payload struct {
		AZP string `json:"azp"`
	}
	if json.Unmarshal(b, &payload) != nil {
		return ""
	}
	return payload.AZP
}
