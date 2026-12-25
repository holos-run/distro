package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/server/common/api"
	"go.temporal.io/server/common/authorization"
	"go.temporal.io/server/common/log"
	"go.temporal.io/server/common/log/tag"
)

// lines is a logger that keeps what Info writes.
type lines struct {
	log.Logger
	all []string
}

func (l *lines) Info(msg string, tags ...tag.Tag) {
	for _, t := range tags {
		msg += fmt.Sprintf(" %s=%v", t.Key(), t.Value())
	}
	l.all = append(l.all, msg)
}

func TestAudit(t *testing.T) {
	const ns = "orders"
	app := &authorization.Claims{AuthType: "app", Subject: "actor/orders/workload-web", Namespaces: map[string]authorization.Role{ns: authorization.RoleWriter}}
	execution := &commonpb.WorkflowExecution{WorkflowId: "order-42", RunId: "r1"}
	line := func(call, namespace, id, run string, allowed bool) string {
		return fmt.Sprintf("audit who=actor/orders/workload-web who-type=app call=%s wf-namespace=%s wf-id=%s wf-run-id=%s allowed=%v", call, namespace, id, run, allowed)
	}
	for _, c := range []struct {
		call, namespace string
		request         any
		want            string
	}{
		{"StartWorkflowExecution", ns, &workflowservice.StartWorkflowExecutionRequest{WorkflowId: "order-42"}, line("StartWorkflowExecution", ns, "order-42", "", true)},
		{"SignalWithStartWorkflowExecution", ns, &workflowservice.SignalWithStartWorkflowExecutionRequest{WorkflowId: "order-42"}, line("SignalWithStartWorkflowExecution", ns, "order-42", "", true)},
		{"SignalWorkflowExecution", ns, &workflowservice.SignalWorkflowExecutionRequest{WorkflowExecution: execution}, line("SignalWorkflowExecution", ns, "order-42", "r1", true)},
		{"TerminateWorkflowExecution", ns, &workflowservice.TerminateWorkflowExecutionRequest{WorkflowExecution: execution}, line("TerminateWorkflowExecution", ns, "order-42", "r1", true)},
		{"ExecuteMultiOperation", ns, &workflowservice.ExecuteMultiOperationRequest{Operations: []*workflowservice.ExecuteMultiOperationRequest_Operation{{
			Operation: &workflowservice.ExecuteMultiOperationRequest_Operation_StartWorkflow{StartWorkflow: &workflowservice.StartWorkflowExecutionRequest{WorkflowId: "order-42"}},
		}}}, line("ExecuteMultiOperation", ns, "order-42", "", true)},
		// Another project's, to change it and to read it.
		{"StartWorkflowExecution", "payments", &workflowservice.StartWorkflowExecutionRequest{WorkflowId: strings.Repeat("x", 2000)}, line("StartWorkflowExecution", "payments", strings.Repeat("x", 1000), "", false)},
		{"DescribeWorkflowExecution", "payments", &workflowservice.DescribeWorkflowExecutionRequest{Execution: execution}, line("DescribeWorkflowExecution", "payments", "order-42", "r1", false)},
		// These say nothing.
		{"DescribeWorkflowExecution", ns, &workflowservice.DescribeWorkflowExecutionRequest{Execution: execution}, ""},
		{"PollWorkflowTaskQueue", ns, &workflowservice.PollWorkflowTaskQueueRequest{}, ""},
		{"RespondActivityTaskCompleted", ns, &workflowservice.RespondActivityTaskCompletedRequest{}, ""},
		{"GetSystemInfo", "", &workflowservice.GetSystemInfoRequest{}, ""},
	} {
		l := &lines{Logger: log.NewNoopLogger()}
		next := newMemberAuthorizer(authorization.NewDefaultAuthorizer())
		target := &authorization.CallTarget{APIName: api.WorkflowServicePrefix + c.call, Namespace: c.namespace, Request: c.request}
		got, err := newAuditAuthorizer(next, l).Authorize(context.Background(), app, target)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := next.Authorize(context.Background(), app, target)
		if got.Decision != want.Decision || got.Principal.GetName() != want.Principal.GetName() {
			t.Errorf("%s: the decision changed: %v, %v", c.call, got, want)
		}
		if line := strings.Join(l.all, "\n"); line != c.want {
			t.Errorf("%s in %s:\n got %s\nwant %s", c.call, c.namespace, line, c.want)
		}
		if _, err := newAuditAuthorizer(next, l).Authorize(context.Background(), nil, target); err != nil {
			t.Errorf("%s with no claims: %v", c.call, err)
		}
	}
}
