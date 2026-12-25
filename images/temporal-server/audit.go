package main

import (
	"context"
	"strings"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/server/common/api"
	"go.temporal.io/server/common/authorization"
	"go.temporal.io/server/common/log"
	"go.temporal.io/server/common/log/tag"
)

// auditAuthorizer writes one log line for each call that changes something and
// for each one that was refused: who called, with which kind of login, what, on
// which workflow, and whether it was allowed. The workflow's history has who
// started or signalled it too (frontend.enablePrincipalPropagation), but goes away
// with the retention, and never has a refused call.
//
// Left out are the allowed calls that only read, those by which a worker gets and
// reports its work, and the health checks. A call with no token is not of
// anybody, so it is left out too. The line says nothing of a workflow's input.
type auditAuthorizer struct {
	next authorization.Authorizer
	log  log.Logger
}

var _ authorization.Authorizer = (*auditAuthorizer)(nil)

func newAuditAuthorizer(next authorization.Authorizer, logger log.Logger) authorization.Authorizer {
	return &auditAuthorizer{next: next, log: logger}
}

// Authorize is next's decision, unchanged.
func (a *auditAuthorizer) Authorize(ctx context.Context, claims *authorization.Claims, target *authorization.CallTarget) (authorization.Result, error) {
	result, err := a.next.Authorize(ctx, claims, target)
	if err != nil || claims == nil || target == nil || authorization.IsHealthCheckAPI(target.APIName) {
		return result, err
	}
	call := target.APIName[strings.LastIndex(target.APIName, "/")+1:]
	allowed := result.Decision == authorization.DecisionAllow
	if allowed && (api.GetMethodMetadata(target.APIName).Access == api.AccessReadOnly || workerCall(call)) {
		return result, nil
	}
	id, run := workflowOf(target.Request)
	a.log.Info("audit",
		tag.String("who", short(claims.Subject)),
		tag.String("who-type", claims.AuthType),
		tag.String("call", call),
		tag.WorkflowNamespace(short(target.Namespace)),
		tag.WorkflowID(short(id)),
		tag.WorkflowRunID(short(run)),
		tag.Bool("allowed", allowed),
	)
	return result, nil
}

// workerCall reports whether call is one of a worker at work.
func workerCall(call string) bool {
	for _, p := range []string{"Poll", "Respond", "RecordActivity", "RecordWorker"} {
		if strings.HasPrefix(call, p) {
			return true
		}
	}
	return call == "ShutdownWorker"
}

// workflowOf returns the workflow and the run that a request names, or nothing.
func workflowOf(request any) (id, run string) {
	switch r := request.(type) {
	case *workflowservice.ExecuteMultiOperationRequest:
		// Its operations are for one workflow, which the first one starts.
		for _, o := range r.GetOperations() {
			if s := o.GetStartWorkflow(); s != nil {
				return s.GetWorkflowId(), ""
			}
		}
	case interface{ GetWorkflowId() string }:
		return r.GetWorkflowId(), ""
	case interface {
		GetWorkflowExecution() *commonpb.WorkflowExecution
	}:
		return r.GetWorkflowExecution().GetWorkflowId(), r.GetWorkflowExecution().GetRunId()
	case interface {
		GetExecution() *commonpb.WorkflowExecution
	}:
		return r.GetExecution().GetWorkflowId(), r.GetExecution().GetRunId()
	}
	return "", ""
}

// short bounds what a caller can put in a line. The server checks a length only
// after this.
func short(s string) string {
	return s[:min(len(s), 1000)]
}
