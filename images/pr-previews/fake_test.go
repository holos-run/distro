package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"connectrpc.com/connect"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-github/v93/github"
	apiv1 "github.com/holos-run/api/gen/holos/api/v1"
	"github.com/holos-run/api/gen/holos/api/v1/apiv1connect"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	testRepo    = "holos-run/onyx-foss"
	testBot     = "pr-previews[bot]"
	testAgent   = "holos-agent[bot]"
	testProject = "onyx"
)

// fakeStacks is an in-memory StackService.
type fakeStacks struct {
	apiv1connect.UnimplementedStackServiceHandler

	mu      sync.Mutex
	stacks  map[string]*apiv1.Stack
	masks   [][]string
	deleted []string
	// pageSize is the most stacks in one page of ListStacks.
	pageSize int
	// lists, creates and deleteCalls count the calls of each.
	lists, creates, deleteCalls int
	// opError, when set, fails every create and update operation.
	opError *status.Status
	// lostCreate makes CreateStack make the stack and answer
	// ALREADY_EXISTS, as a retry after a lost answer would see.
	lostCreate bool
	// unimplemented answers every call UNIMPLEMENTED.
	unimplemented bool
	// createDelay holds a create, so concurrent creates overlap.
	createDelay time.Duration
}

var errUnimplemented = connect.NewError(connect.CodeUnimplemented, errors.New("not served here"))

func (f *fakeStacks) down() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.unimplemented
}

func newFakeStacks() *fakeStacks {
	return &fakeStacks{stacks: map[string]*apiv1.Stack{}, pageSize: 2}
}

func (f *fakeStacks) put(s *apiv1.Stack) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stacks[s.GetName()] = s
}

func (f *fakeStacks) get(name string) *apiv1.Stack {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.stacks[name]; ok {
		return proto.CloneOf(s)
	}
	return nil
}

// ready marks a stack ready at uri, as the platform would.
func (f *fakeStacks) ready(name, uri string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.stacks[name]
	s.State = apiv1.Stack_STATE_READY
	s.Uri = uri
}

func (f *fakeStacks) GetStack(_ context.Context, req *connect.Request[apiv1.GetStackRequest]) (*connect.Response[apiv1.Stack], error) {
	if f.down() {
		return nil, errUnimplemented
	}
	s := f.get(req.Msg.GetName())
	if s == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s not found", req.Msg.GetName()))
	}
	return connect.NewResponse(s), nil
}

func (f *fakeStacks) ListStacks(_ context.Context, req *connect.Request[apiv1.ListStacksRequest]) (*connect.Response[apiv1.ListStacksResponse], error) {
	if f.down() {
		return nil, errUnimplemented
	}
	// As the Holos API does today: filters are refused.
	if req.Msg.GetFilter() != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("filter: is not supported yet"))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	var names []string
	for name := range f.stacks {
		if strings.HasPrefix(name, req.Msg.GetParent()+"/") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	start := 0
	if t := req.Msg.GetPageToken(); t != "" {
		var err error
		if start, err = strconv.Atoi(t); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("page token %q", t))
		}
	}
	end := min(start+f.pageSize, len(names))
	resp := &apiv1.ListStacksResponse{}
	for _, name := range names[start:end] {
		resp.Stacks = append(resp.Stacks, proto.CloneOf(f.stacks[name]))
	}
	if end < len(names) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return connect.NewResponse(resp), nil
}

func (f *fakeStacks) CreateStack(_ context.Context, req *connect.Request[apiv1.CreateStackRequest]) (*connect.Response[longrunningpb.Operation], error) {
	if f.down() {
		return nil, errUnimplemented
	}
	f.mu.Lock()
	delay := f.createDelay
	f.mu.Unlock()
	time.Sleep(delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	name := req.Msg.GetParent() + "/stacks/" + req.Msg.GetStackId()
	if _, ok := f.stacks[name]; ok {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s exists", name))
	}
	s := proto.CloneOf(req.Msg.GetStack())
	s.Name = name
	s.State = apiv1.Stack_STATE_CREATING
	f.stacks[name] = s
	if f.lostCreate {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s exists", name))
	}
	return f.operation("create-" + req.Msg.GetStackId()), nil
}

// operation is a running operation, or a done one with opError.
func (f *fakeStacks) operation(name string) *connect.Response[longrunningpb.Operation] {
	op := &longrunningpb.Operation{Name: "operations/" + name}
	if f.opError != nil {
		op.Done = true
		op.Result = &longrunningpb.Operation_Error{Error: f.opError}
	}
	return connect.NewResponse(op)
}

func (f *fakeStacks) UpdateStack(_ context.Context, req *connect.Request[apiv1.UpdateStackRequest]) (*connect.Response[longrunningpb.Operation], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := req.Msg.GetStack()
	s, ok := f.stacks[want.GetName()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s not found", want.GetName()))
	}
	paths := req.Msg.GetUpdateMask().GetPaths()
	f.masks = append(f.masks, paths)
	for _, p := range paths {
		switch p {
		case "image":
			s.Image = want.GetImage()
		case "images":
			s.Images = want.GetImages()
		case "labels":
			s.Labels = want.GetLabels()
		default:
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("path %q", p))
		}
	}
	s.State = apiv1.Stack_STATE_UPDATING
	return f.operation("update"), nil
}

func (f *fakeStacks) DeleteStack(_ context.Context, req *connect.Request[apiv1.DeleteStackRequest]) (*connect.Response[longrunningpb.Operation], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteCalls++
	if _, ok := f.stacks[req.Msg.GetName()]; !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s not found", req.Msg.GetName()))
	}
	delete(f.stacks, req.Msg.GetName())
	f.deleted = append(f.deleted, req.Msg.GetName())
	return connect.NewResponse(&longrunningpb.Operation{Name: "operations/delete"}), nil
}

// fakeGitHub serves the few REST endpoints the controller uses.
type fakeGitHub struct {
	mu       sync.Mutex
	prs      map[int]*github.PullRequest
	perms    map[string]string
	comments map[int][]*github.IssueComment
	nextID   int64
	edits    int
}

func newFakeGitHub() *fakeGitHub {
	return &fakeGitHub{prs: map[int]*github.PullRequest{}, perms: map[string]string{}, comments: map[int][]*github.IssueComment{}}
}

func (f *fakeGitHub) handler() http.Handler {
	const repo = "/api/v3/repos/{owner}/{repo}"
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+repo+"/pulls", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []*github.PullRequest
		for _, n := range slices.Sorted(maps.Keys(f.prs)) {
			pr := f.prs[n]
			if pr.GetState() == r.URL.Query().Get("state") && pr.GetBase().GetRef() == r.URL.Query().Get("base") {
				out = append(out, pr)
			}
		}
		writePage(w, r, out)
	})
	mux.HandleFunc("GET "+repo+"/pulls/{n}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		n, _ := strconv.Atoi(r.PathValue("n"))
		pr, ok := f.prs[n]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		writeJSON(w, pr)
	})
	mux.HandleFunc("GET "+repo+"/collaborators/{user}/permission", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		role, ok := f.perms[r.PathValue("user")]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		// GitHub's permission folds maintain into write and triage
		// into read; role_name keeps them.
		perm := map[string]string{"maintain": "write", "triage": "read"}[role]
		if perm == "" {
			perm = role
		}
		writeJSON(w, map[string]string{"permission": perm, "role_name": role})
	})
	mux.HandleFunc("GET "+repo+"/issues/{n}/comments", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		n, _ := strconv.Atoi(r.PathValue("n"))
		writePage(w, r, f.comments[n])
	})
	mux.HandleFunc("POST "+repo+"/issues/{n}/comments", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		n, _ := strconv.Atoi(r.PathValue("n"))
		var req github.IssueCommentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.nextID++
		c := &github.IssueComment{ID: github.Ptr(f.nextID), Body: github.Ptr(req.Body), User: &github.User{Login: github.Ptr(testBot)}}
		f.comments[n] = append(f.comments[n], c)
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, c)
	})
	mux.HandleFunc("PATCH "+repo+"/issues/comments/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var req github.IssueCommentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, cs := range f.comments {
			for _, c := range cs {
				if c.GetID() == id {
					if c.GetUser().GetLogin() != testBot {
						http.Error(w, `{"message":"Forbidden"}`, http.StatusForbidden)
						return
					}
					c.Body = github.Ptr(req.Body)
					f.edits++
					writeJSON(w, c)
					return
				}
			}
		}
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusTeapot)
	})
	return mux
}

// ghPageSize is the most items in a page of a fake GitHub list, whatever
// per_page asks, so the controller's paging is exercised.
const ghPageSize = 2

// writePage writes the page of items that r's page parameter asks for, with
// a Link header to the next page, as GitHub does.
func writePage[T any](w http.ResponseWriter, r *http.Request, items []T) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	start := min((page-1)*ghPageSize, len(items))
	end := min(start+ghPageSize, len(items))
	if end < len(items) {
		next := *r.URL
		q := next.Query()
		q.Set("page", strconv.Itoa(page+1))
		next.RawQuery = q.Encode()
		w.Header().Set("Link", fmt.Sprintf(`<http://%s%s>; rel="next"`, r.Host, next.String()))
	}
	writeJSON(w, items[start:end])
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// openPR adds an open pull request n to the fork's base branch, from a
// branch of the fork, by author at head sha.
func (f *fakeGitHub) openPR(n int, author, sha string, labels ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr := &github.PullRequest{
		Number: github.Ptr(n),
		State:  github.Ptr("open"),
		User:   &github.User{Login: github.Ptr(author)},
		Body:   github.Ptr("Fixes the thing.\n\nDeveloper: Ada Lovelace\n"),
		Head:   &github.PullRequestBranch{SHA: github.Ptr(sha), Repo: &github.Repository{FullName: github.Ptr(testRepo)}},
		Base:   &github.PullRequestBranch{Ref: github.Ptr("holos"), Repo: &github.Repository{FullName: github.Ptr(testRepo)}},
	}
	for _, l := range labels {
		pr.Labels = append(pr.Labels, &github.Label{Name: l})
	}
	f.prs[n] = pr
}

func (f *fakeGitHub) update(n int, fn func(*github.PullRequest)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.prs[n])
}

func (f *fakeGitHub) commentsOf(n int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.comments[n] {
		out = append(out, c.GetBody())
	}
	return out
}

// harness is a Reconciler wired to a fake GitHub, a fake Holos API and an
// in-process registry.
type harness struct {
	t        *testing.T
	gh       *fakeGitHub
	stacks   *fakeStacks
	registry string
	r        *Reconciler
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, gh: newFakeGitHub(), stacks: newFakeStacks()}

	ghSrv := httptest.NewServer(h.gh.handler())
	t.Cleanup(ghSrv.Close)
	gh, err := github.NewClient(github.WithEnterpriseURLs(ghSrv.URL, ghSrv.URL))
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle(apiv1connect.NewStackServiceHandler(h.stacks))
	apiSrv := httptest.NewServer(mux)
	t.Cleanup(apiSrv.Close)

	regSrv := httptest.NewServer(registry.New(registry.Logger(discardLogger())))
	t.Cleanup(regSrv.Close)
	h.registry = strings.TrimPrefix(regSrv.URL, "http://")

	cfg := &Config{
		Repository:  testRepo,
		BaseBranch:  "holos",
		Authors:     []string{testAgent},
		Label:       "preview",
		MaxPreviews: 3,
		Images: []Image{
			{Container: "api", Repository: h.registry + "/holos-run/onyx-app"},
			{Container: "web", Repository: h.registry + "/holos-run/onyx-web"},
		},
		StackImage: "api",
		Project:    testProject,
		Kind:       "onyx-preview",
		Layers:     []string{"onyx-data"},
	}
	h.r = &Reconciler{
		Config:        cfg,
		GitHub:        gh,
		Stacks:        apiv1connect.NewStackServiceClient(apiSrv.Client(), apiSrv.URL),
		Registry:      &Registry{},
		CommentAuthor: testBot,
		Log:           slog.New(slog.DiscardHandler),
	}
	return h
}

// pushImages pushes every configured image's sha-<sha> tag.
func (h *harness) pushImages(sha string) {
	h.t.Helper()
	for _, img := range h.r.Config.Images {
		pushImage(h.t, img.Ref(sha), false)
	}
}

func pushImage(t *testing.T, ref string, index bool) {
	t.Helper()
	tag, err := name.NewTag(ref)
	if err != nil {
		t.Fatal(err)
	}
	if index {
		idx, err := random.Index(64, 1, 2)
		if err != nil {
			t.Fatal(err)
		}
		if err := remote.WriteIndex(tag, idx); err != nil {
			t.Fatal(err)
		}
		return
	}
	img, err := random.Image(64, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Write(tag, img); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) reconcile(n int) time.Duration {
	h.t.Helper()
	after, err := h.r.Reconcile(context.Background(), n)
	if err != nil {
		h.t.Fatalf("reconcile %d: %v", n, err)
	}
	return after
}

func discardLogger() *log.Logger { return log.New(io.Discard, "", 0) }
