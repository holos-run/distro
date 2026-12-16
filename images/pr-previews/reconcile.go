package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"connectrpc.com/connect"
	"github.com/google/go-github/v93/github"
	apiv1 "github.com/holos-run/api/gen/holos/api/v1"
	"github.com/holos-run/api/gen/holos/api/v1/apiv1connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

// How long the reconcile waits before it looks again.
const (
	// imageWait is the wait for a head's images, which the fork's workflow
	// builds after the head is pushed.
	imageWait = 30 * time.Second
	// stackWait is the wait for a stack to be made or changed.
	stackWait = 15 * time.Second
	// capWait is the wait of a pull request over the cap for another
	// preview to close.
	capWait = 5 * time.Minute
	// failedWait is the wait after a stack failed, which may be the
	// platform's and pass.
	failedWait = 3 * time.Minute
)

// commentMarker marks the controller's own comment on a pull request.
const commentMarker = "<!-- holos-pr-preview -->"

// Reconciler makes a pull request's preview what the pull request asks for:
// a stack at its head while it is open and eligible, and none otherwise,
// with one comment that says where the preview is.
type Reconciler struct {
	Config   *Config
	GitHub   *github.Client
	Stacks   apiv1connect.StackServiceClient
	Registry *Registry
	// CommentAuthor is the login of the controller's own comments, the
	// GitHub App's bot. Empty matches a marked comment of any author.
	CommentAuthor string
	Log           *slog.Logger

	// createMu holds the count of previews and the create together, so
	// the cap holds across the workers of one replica.
	createMu sync.Mutex
}

func (r *Reconciler) ownerRepo() (string, string) {
	owner, repo, _ := strings.Cut(r.Config.Repository, "/")
	return owner, repo
}

func (r *Reconciler) parent() string { return "projects/" + r.Config.Project }

func (r *Reconciler) stackName(n int) string { return r.parent() + "/stacks/" + stackID(n) }

// Reconcile reconciles pull request n. It returns how long to wait before
// reconciling it again, or zero for not until something changes.
func (r *Reconciler) Reconcile(ctx context.Context, n int) (time.Duration, error) {
	log := r.Log.With("pr", n)
	owner, repo := r.ownerRepo()
	pr, resp, err := r.GitHub.PullRequests.Get(ctx, owner, repo, n)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return 0, r.remove(ctx, log, n, "", "")
		}
		return 0, fmt.Errorf("getting pull request %d: %w", n, err)
	}
	if pr.GetState() != "open" {
		return 0, r.remove(ctx, log, n,
			"The preview was deleted when the pull request closed.",
			"The pull request closed before it had a preview.")
	}
	why, err := r.ineligible(ctx, pr)
	if err != nil {
		return 0, err
	}
	if why != "" {
		log.Info("not previewed", "why", why)
		return 0, r.remove(ctx, log, n,
			"The preview was deleted: the pull request is no longer eligible for one.",
			"No preview: the pull request is no longer eligible for one.")
	}

	sha := pr.GetHead().GetSHA()
	refs, missing, err := r.Registry.Resolve(ctx, r.Config.Images, sha)
	if err != nil {
		return 0, err
	}
	if len(missing) > 0 {
		log.Info("waiting for images", "head", sha, "missing", missing)
		return imageWait, nil
	}

	want := r.desired(pr, refs)
	got, err := r.getStack(ctx, n)
	if err != nil {
		return 0, err
	}
	if got == nil {
		return r.create(ctx, log, n, want)
	}
	if !managed(got) {
		log.Warn("stack not made by the controller; leaving it alone", "stack", got.GetName())
		return 0, nil
	}
	if changed(got, want) {
		op, err := r.Stacks.UpdateStack(ctx, connect.NewRequest(&apiv1.UpdateStackRequest{
			Stack:      want,
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"image", "images", "labels"}},
		}))
		if err != nil {
			return 0, fmt.Errorf("updating stack %s: %w", want.GetName(), err)
		}
		if err := operationError(op.Msg); err != nil {
			return 0, fmt.Errorf("updating stack %s: %w", want.GetName(), err)
		}
		log.Info("updated stack", "stack", want.GetName(), "head", sha, "operation", op.Msg.GetName())
		return stackWait, nil
	}

	switch got.GetState() {
	case apiv1.Stack_STATE_READY, apiv1.Stack_STATE_SLEEPING:
		if got.GetUri() == "" {
			return stackWait, nil
		}
		body := fmt.Sprintf("Preview of %s: %s\n\nIt is behind the platform's sign-in, and sleeps when nobody uses it.", sha, got.GetUri())
		return 0, r.comment(ctx, n, body, true)
	case apiv1.Stack_STATE_FAILED:
		// The conditions may name the platform's internals, so they go to
		// the log, not to the public pull request.
		for _, c := range got.GetConditions() {
			log.Warn("stack failed", "stack", got.GetName(), "type", c.GetType(), "reason", c.GetReason(), "message", c.GetMessage())
		}
		body := fmt.Sprintf("The preview of %s failed. A maintainer can read why in the controller's log.", sha)
		return failedWait, r.comment(ctx, n, body, true)
	}
	return stackWait, nil
}

// create makes pull request n's stack, unless the project is at the cap.
// The count and the create hold createMu, so two workers cannot both take
// the last slot. It counts on one replica: two would each hold their own.
func (r *Reconciler) create(ctx context.Context, log *slog.Logger, n int, want *apiv1.Stack) (time.Duration, error) {
	r.createMu.Lock()
	defer r.createMu.Unlock()
	previews, err := r.ManagedStacks(ctx)
	if err != nil {
		return 0, err
	}
	if len(previews) >= r.Config.MaxPreviews {
		log.Info("over the cap of previews", "open", len(previews), "max", r.Config.MaxPreviews)
		body := fmt.Sprintf("No preview yet: the project already has %d open previews, the most allowed. "+
			"This pull request gets one when another preview is deleted.", len(previews))
		return capWait, r.comment(ctx, n, body, true)
	}
	op, err := r.Stacks.CreateStack(ctx, connect.NewRequest(&apiv1.CreateStackRequest{
		Parent:  r.parent(),
		Stack:   want,
		StackId: stackID(n),
	}))
	if connect.CodeOf(err) == connect.CodeAlreadyExists {
		// Made since getStack looked, by an earlier create whose answer
		// was lost: the next reconcile reads it.
		log.Info("stack already exists", "stack", want.GetName())
		return stackWait, nil
	}
	if err != nil {
		return 0, fmt.Errorf("creating stack %s: %w", want.GetName(), err)
	}
	if err := operationError(op.Msg); err != nil {
		return 0, fmt.Errorf("creating stack %s: %w", want.GetName(), err)
	}
	log.Info("created stack", "stack", want.GetName(), "operation", op.Msg.GetName())
	return stackWait, nil
}

// operationError is the error of an operation that is done and failed, as a
// Connect error with its code, or nil.
func operationError(op *longrunningpb.Operation) error {
	st := op.GetError()
	if !op.GetDone() || st == nil {
		return nil
	}
	return connect.NewError(connect.Code(st.GetCode()), fmt.Errorf("operation %s failed: %s", op.GetName(), st.GetMessage()))
}

// managed reports whether the controller made stack s.
func managed(s *apiv1.Stack) bool {
	return s.GetLabels()[labelManagedBy] == managedBy
}

// ineligible says why pull request pr gets no preview, or returns empty if
// it gets one.
func (r *Reconciler) ineligible(ctx context.Context, pr *github.PullRequest) (string, error) {
	if head := pr.GetHead().GetRepo().GetFullName(); !strings.EqualFold(head, r.Config.Repository) {
		return fmt.Sprintf("the head is in %q, not %s", head, r.Config.Repository), nil
	}
	if base := pr.GetBase().GetRef(); base != r.Config.BaseBranch {
		return fmt.Sprintf("the base is %q, not %s", base, r.Config.BaseBranch), nil
	}
	author := pr.GetUser().GetLogin()
	for _, a := range r.Config.Authors {
		if strings.EqualFold(a, author) {
			return "", nil
		}
	}
	for _, l := range pr.Labels {
		if l.GetName() == r.Config.Label {
			return "", nil
		}
	}
	owner, repo := r.ownerRepo()
	perm, resp, err := r.GitHub.Repositories.GetPermissionLevel(ctx, owner, repo, author)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return fmt.Sprintf("%s is not a collaborator and the pull request has no %q label", author, r.Config.Label), nil
		}
		return "", fmt.Errorf("getting the permission of %s: %w", author, err)
	}
	// permission is admin, write, read or none; maintain reads as write
	// and triage as read.
	switch p := perm.GetPermission(); p {
	case "admin", "write":
		return "", nil
	default:
		return fmt.Sprintf("%s has %q permission and the pull request has no %q label", author, p, r.Config.Label), nil
	}
}

// desired is the stack of pull request pr at its head. Its
// refs are the images' references by container, pinned by digest.
func (r *Reconciler) desired(pr *github.PullRequest, refs map[string]string) *apiv1.Stack {
	sha := pr.GetHead().GetSHA()
	images := maps.Clone(refs)
	layers := make([]string, 0, len(r.Config.Layers))
	for _, l := range r.Config.Layers {
		layers = append(layers, r.parent()+"/layers/"+l)
	}
	return &apiv1.Stack{
		Name:   r.stackName(pr.GetNumber()),
		Kind:   r.parent() + "/kinds/" + r.Config.Kind,
		Layers: layers,
		Image:  images[r.Config.StackImage],
		Images: images,
		Labels: stackLabels(pr.GetNumber(), pr.GetUser().GetLogin(), pr.GetBody(), sha),
	}
}

// changed reports whether got differs from want in a field the controller
// updates.
func changed(got, want *apiv1.Stack) bool {
	return got.GetImage() != want.GetImage() ||
		!maps.Equal(got.GetImages(), want.GetImages()) ||
		!maps.Equal(got.GetLabels(), want.GetLabels())
}

// getStack returns pull request n's stack, or nil if there is none.
func (r *Reconciler) getStack(ctx context.Context, n int) (*apiv1.Stack, error) {
	resp, err := r.Stacks.GetStack(ctx, connect.NewRequest(&apiv1.GetStackRequest{Name: r.stackName(n)}))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting stack %s: %w", r.stackName(n), err)
	}
	return resp.Msg, nil
}

// remove deletes pull request n's stack if the controller made it, and
// edits the controller's comment, if there is one, to say deleted, or
// noStack when there was no stack. An empty note leaves the comment.
func (r *Reconciler) remove(ctx context.Context, log *slog.Logger, n int, deleted, noStack string) error {
	got, err := r.getStack(ctx, n)
	if err != nil {
		return err
	}
	// With no stack, a comment that already says the stack was deleted
	// stays: that is the later reconciles of a closed pull request.
	note, keep := noStack, deleted
	switch {
	case got == nil:
	case !managed(got):
		log.Warn("stack not made by the controller; leaving it alone", "stack", got.GetName())
	default:
		_, err := r.Stacks.DeleteStack(ctx, connect.NewRequest(&apiv1.DeleteStackRequest{Name: got.GetName()}))
		if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			return fmt.Errorf("deleting stack %s: %w", got.GetName(), err)
		}
		log.Info("deleted stack", "stack", got.GetName())
		note, keep = deleted, ""
	}
	if note == "" {
		return nil
	}
	return r.setComment(ctx, n, note, false, keep)
}

// ManagedStacks lists the stacks the controller made in the project: every
// stack, page by page, kept when its managed-by label is the controller's.
// The labels are matched here, since the Holos API does not evaluate list
// filters yet.
func (r *Reconciler) ManagedStacks(ctx context.Context) ([]*apiv1.Stack, error) {
	var out []*apiv1.Stack
	req := &apiv1.ListStacksRequest{Parent: r.parent(), PageSize: 100}
	for {
		resp, err := r.Stacks.ListStacks(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, fmt.Errorf("listing stacks of %s: %w", r.parent(), err)
		}
		for _, s := range resp.Msg.GetStacks() {
			if managed(s) {
				out = append(out, s)
			}
		}
		if resp.Msg.GetNextPageToken() == "" {
			return out, nil
		}
		req.PageToken = resp.Msg.GetNextPageToken()
	}
}

// comment makes the controller's comment on pull request n say text. It
// edits the comment if there is one and it says something else, and makes
// one if there is none and create is set.
func (r *Reconciler) comment(ctx context.Context, n int, text string, create bool) error {
	return r.setComment(ctx, n, text, create, "")
}

// setComment is comment, but leaves a comment that already says keep.
func (r *Reconciler) setComment(ctx context.Context, n int, text string, create bool, keep string) error {
	body := commentMarker + "\n" + text
	c, err := r.findComment(ctx, n)
	if err != nil {
		return err
	}
	owner, repo := r.ownerRepo()
	switch {
	case c == nil && !create:
		return nil
	case keep != "" && c.GetBody() == commentMarker+"\n"+keep:
		return nil
	case c == nil:
		if _, _, err := r.GitHub.Issues.CreateComment(ctx, owner, repo, n, github.IssueCommentRequest{Body: body}); err != nil {
			return fmt.Errorf("commenting on pull request %d: %w", n, err)
		}
		r.Log.Info("commented", "pr", n)
	case c.GetBody() != body:
		if _, _, err := r.GitHub.Issues.UpdateComment(ctx, owner, repo, c.GetID(), github.IssueCommentRequest{Body: body}); err != nil {
			return fmt.Errorf("editing comment %d on pull request %d: %w", c.GetID(), n, err)
		}
		r.Log.Info("edited comment", "pr", n, "comment", c.GetID())
	}
	return nil
}

// findComment returns the controller's comment on pull request n, or nil.
func (r *Reconciler) findComment(ctx context.Context, n int) (*github.IssueComment, error) {
	owner, repo := r.ownerRepo()
	opts := &github.IssueListCommentsOptions{ListOptions: github.ListOptions{PerPage: 100}}
	for {
		comments, resp, err := r.GitHub.Issues.ListComments(ctx, owner, repo, n, opts)
		if err != nil {
			return nil, fmt.Errorf("listing comments of pull request %d: %w", n, err)
		}
		i := slices.IndexFunc(comments, func(c *github.IssueComment) bool {
			if r.CommentAuthor != "" && !strings.EqualFold(c.GetUser().GetLogin(), r.CommentAuthor) {
				return false
			}
			return strings.HasPrefix(c.GetBody(), commentMarker)
		})
		if i >= 0 {
			return comments[i], nil
		}
		if resp.NextPage == 0 {
			return nil, nil
		}
		opts.Page = resp.NextPage
	}
}
