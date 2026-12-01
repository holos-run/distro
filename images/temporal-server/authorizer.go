package main

import (
	"context"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/server/common/api"
	"go.temporal.io/server/common/authorization"
)

// memberClusterReads are the cluster-scoped, read-only APIs a member may call
// with a namespace role and no system role. They are the ones temporalio/ui
// 2.56.1 calls before it shows a namespace, in routes/(app)/+layout.ts:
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
func (a *memberAuthorizer) Authorize(ctx context.Context, claims *authorization.Claims, target *authorization.CallTarget) (authorization.Result, error) {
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

// namespaceReader reports whether claims hold the reader role, or more, in
// some namespace, compared as the default authorizer compares a role with the
// one an API requires.
func namespaceReader(claims *authorization.Claims) bool {
	for _, role := range claims.Namespaces {
		if role >= authorization.RoleReader {
			return true
		}
	}
	return false
}
