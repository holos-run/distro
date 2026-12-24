package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// source is where the records come from, a cluster or a test's.
type source interface {
	list(ctx context.Context, args ...string) (*objects, error)
	metrics(ctx context.Context) ([][]byte, error)
	query(ctx context.Context, store, query string) ([]byte, error)
}

// call is one row of the list: who calls which pods on which port. Pods made
// from one template, and instances whose names differ by a hash, are one row.
type call struct {
	project, pod, port string
	caller, identity   string
}

type seen struct {
	connections, refused, failed int
	first, last                  string
	unlogged                     float64 // counted by the metrics, and not in the log
}

// anyTime matches a LogsQL duration, so that -since cannot add to the query.
var anyTime = regexp.MustCompile(`^[0-9]+[smhdwy]$`)

// logQuery counts the connections that arrived at the projects' pods. The store
// does the counting, since a busy cluster writes a gigabyte of these a day.
func logQuery(since string, projects []string) (string, error) {
	if !anyTime.MatchString(since) {
		return "", fmt.Errorf("-since %q is not a duration such as 7d or 12h", since)
	}
	return `_time:` + since + ` {"resource.attribute.service.name"="ztunnel"} "inbound"` +
		` | unpack_logfmt from _msg fields (src.addr, src.workload, src.namespace, src.identity, dst.addr, dst.hbone_addr, dst.workload, dst.namespace, direction, error)` +
		` | filter direction:=inbound dst.namespace:in(` + strings.Join(projects, ",") + `)` +
		` | extract "<src_ip>:<_>" from src.addr` +
		` | stats by (src_ip, src.workload, src.namespace, src.identity, dst.addr, dst.hbone_addr, dst.workload, dst.namespace)` +
		` count() connections, count() if (error:"policy rejection") refused, count() if (error:*) failed, min(_time) first, max(_time) last`, nil
}

// row is one line of logQuery's answer. A field that is absent is empty.
type row struct {
	SrcIP        string `json:"src_ip"`
	SrcWorkload  string `json:"src.workload"`
	SrcNamespace string `json:"src.namespace"`
	SrcIdentity  string `json:"src.identity"`
	DstAddr      string `json:"dst.addr"`
	DstHBONE     string `json:"dst.hbone_addr"`
	DstWorkload  string `json:"dst.workload"`
	DstNamespace string `json:"dst.namespace"`
	Connections  string `json:"connections"`
	Refused      string `json:"refused"`
	Failed       string `json:"failed"`
	First        string `json:"first"`
	Last         string `json:"last"`
}

var (
	replica  = regexp.MustCompile(`-[0-9a-f]{8,10}-[a-z0-9]{5}$`)
	ordinal  = regexp.MustCompile(`-[0-9]+$`)
	instance = regexp.MustCompile(`-[0-9a-f]{16}(-|$)`)
)

// workload is the name a pod shares with the others like it: web-6cb9965649-pvbrz
// is web, and the instance db-21d0c3629783f7d8-1 of a Database is db-*.
func workload(pod string) string {
	pod = replica.ReplaceAllString(pod, "")
	pod = ordinal.ReplaceAllString(pod, "")
	return instance.ReplaceAllString(pod, "-*$1")
}

func fromLog(calls map[call]*seen, answer []byte) error {
	dec := json.NewDecoder(bytes.NewReader(answer))
	for {
		var r row
		if err := dec.Decode(&r); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("the log store's answer: %w", err)
		}
		// A pod of the project itself with no identity is listed: a policy that
		// allows the project by its namespace refuses it.
		if r.SrcNamespace == r.DstNamespace && r.SrcIdentity != "" {
			continue
		}
		var counts [3]int
		for i, v := range []string{r.Connections, r.Refused, r.Failed} {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("the log store's answer: %w", err)
			}
			counts[i] = n
		}
		// Over HBONE dst.addr is ztunnel's port, and hbone_addr the pod's.
		addr := cmp.Or(r.DstHBONE, r.DstAddr)
		caller := r.SrcIP
		if r.SrcWorkload != "" {
			caller = r.SrcNamespace + "/" + workload(r.SrcWorkload)
		}
		k := call{
			project: r.DstNamespace, pod: workload(r.DstWorkload), port: addr[strings.LastIndex(addr, ":")+1:],
			caller: caller, identity: r.SrcIdentity,
		}
		s := calls[k]
		if s == nil {
			s = &seen{first: r.First, last: r.Last}
			calls[k] = s
		}
		s.connections += counts[0]
		s.refused += counts[1]
		s.failed += counts[2] - counts[1]
		s.first, s.last = min(s.first, r.First), max(s.last, r.Last)
	}
}

// noAddress is a caller that ztunnel cannot name: the metrics leave out the
// address that the log has.
const noAddress = "an address that is no pod's"

var label = regexp.MustCompile(`(\w+)="([^"]*)"`)

// fromMetrics adds the connections that ztunnel has counted since it started and
// that the log has no record of: one that is still open, or one from before the
// log begins. The metrics have no port and no address, so each caller and pod
// gets one row for them, beside the rows of the log.
func fromMetrics(calls map[call]*seen, projects []string, metrics [][]byte) error {
	type count struct{ opened, closed, logged float64 }
	counts := map[call]*count{}
	at := func(k call) *count {
		if counts[k] == nil {
			counts[k] = &count{}
		}
		return counts[k]
	}
	lines := bufio.NewScanner(bytes.NewReader(bytes.Join(metrics, []byte("\n"))))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := lines.Text()
		opened := strings.HasPrefix(line, "istio_tcp_connections_opened_total{")
		if !opened && !strings.HasPrefix(line, "istio_tcp_connections_closed_total{") {
			continue
		}
		l := map[string]string{}
		for _, m := range label.FindAllStringSubmatch(line, -1) {
			l[m[1]] = m[2]
		}
		project, identity := l["destination_workload_namespace"], l["source_principal"]
		if identity == "unknown" {
			identity = ""
		}
		if l["reporter"] != "destination" || !slices.Contains(projects, project) || l["source_workload_namespace"] == project && identity != "" {
			continue
		}
		value, err := strconv.ParseFloat(line[strings.LastIndex(line, " ")+1:], 64)
		if err != nil {
			return fmt.Errorf("ztunnel's metrics: %w", err)
		}
		caller := noAddress
		if l["source_workload"] != "unknown" {
			caller = l["source_workload_namespace"] + "/" + workload(l["source_workload"])
		}
		c := at(call{project: project, pod: workload(l["destination_workload"]), caller: caller, identity: identity})
		if opened {
			c.opened += value
		} else {
			c.closed += value
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("ztunnel's metrics: %w", err)
	}
	for k, s := range calls {
		k.port = ""
		if !strings.Contains(k.caller, "/") {
			k.caller = noAddress
		}
		at(k).logged += float64(s.connections)
	}
	for k, c := range counts {
		// The log can go back further than the metrics, so a caller with more
		// records than counts can still have a connection open.
		if n := max(c.opened-c.logged, c.opened-c.closed); n > 0 {
			calls[k] = &seen{unlogged: n}
		}
	}
	return nil
}

// notInMesh lists the running pods that ztunnel is not in front of: it does not
// see who calls them, and a policy does not hold for them.
func notInMesh(pods *objects, projects []string) []string {
	var names []string
	for _, p := range pods.Items {
		if slices.Contains(projects, p.Metadata.Namespace) && p.Status.Phase == "Running" &&
			p.Metadata.Annotations["ambient.istio.io/redirection"] != "enabled" {
			names = append(names, p.Metadata.Namespace+"/"+p.Metadata.Name)
		}
	}
	slices.Sort(names)
	return names
}

func run(ctx context.Context, w io.Writer, src source, store, since string) error {
	namespaces, err := src.list(ctx, "namespaces")
	if err != nil {
		return err
	}
	exists := map[string]bool{}
	var projects, outside []string
	for _, n := range namespaces.Items {
		exists[n.Metadata.Name] = true
		switch {
		case n.Metadata.Labels["holos.run/project"] == "":
		case n.Metadata.Labels["istio.io/dataplane-mode"] == "ambient":
			projects = append(projects, n.Metadata.Name)
		default:
			outside = append(outside, n.Metadata.Name)
		}
	}
	if len(projects) == 0 {
		return fmt.Errorf("no namespace in the mesh has the label holos.run/project")
	}
	query, err := logQuery(since, projects)
	if err != nil {
		return err
	}
	answer, err := src.query(ctx, store, query)
	if err != nil {
		return err
	}
	calls := map[call]*seen{}
	if err := fromLog(calls, answer); err != nil {
		return err
	}
	metrics, err := src.metrics(ctx)
	if err != nil {
		return err
	}
	if err := fromMetrics(calls, projects, metrics); err != nil {
		return err
	}
	pods, err := src.list(ctx, "pods", "-A")
	if err != nil {
		return err
	}
	// How far back the log goes, since the store may keep less than was asked.
	oldest, err := src.query(ctx, store, `_time:`+since+` {"resource.attribute.service.name"="ztunnel"} | stats by ("resource.attribute.k8s.node.name") min(_time) first`)
	if err != nil {
		return err
	}
	return write(w, calls, projects, outside, notInMesh(pods, projects), exists, oldest)
}

func write(w io.Writer, calls map[call]*seen, projects, outside, unseen []string, exists map[string]bool, oldest []byte) error {
	var b strings.Builder
	b.WriteString("| Project | Pod | Port | Caller | Identity in the mesh | Connections | Refused by a policy | Failed | First | Last |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	keys := slices.SortedFunc(maps.Keys(calls), func(a, b call) int {
		return cmp.Or(cmp.Compare(a.project, b.project), cmp.Compare(a.pod, b.pod), cmp.Compare(a.port, b.port),
			cmp.Compare(a.caller, b.caller), cmp.Compare(a.identity, b.identity))
	})
	called := map[string]bool{}
	for _, k := range keys {
		called[k.project] = true
		s := calls[k]
		caller := k.caller
		if ns, _, ok := strings.Cut(caller, "/"); ok && !exists[ns] {
			caller += " (its namespace is gone)"
		}
		identity := cmp.Or(k.identity, "none")
		if s.unlogged > 0 {
			fmt.Fprintf(&b, "| %s | %s | not known | %s | %s | %.0f more, not in the log | | | | |\n", k.project, k.pod, caller, identity, s.unlogged)
			continue
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %d | %d | %d | %s | %s |\n",
			k.project, k.pod, k.port, caller, identity, s.connections, s.refused, s.failed, minute(s.first), minute(s.last))
	}
	var quiet []string
	for _, p := range projects {
		if !called[p] {
			quiet = append(quiet, p)
		}
	}
	if len(quiet) > 0 {
		fmt.Fprintf(&b, "\nNo record of a call from outside to: %s.\n", strings.Join(quiet, ", "))
	}
	if len(outside) > 0 {
		fmt.Fprintf(&b, "\nNot in the mesh, so nothing is known of these: %s.\n", strings.Join(outside, ", "))
	}
	if len(unseen) > 0 {
		fmt.Fprintf(&b, "\nPods that are not in the mesh, whose callers are not known and which no policy holds: %s.\n", strings.Join(unseen, ", "))
	}
	b.WriteString("\nThe log goes back to:\n\n")
	dec := json.NewDecoder(bytes.NewReader(oldest))
	var nodes []string
	for {
		var n struct {
			Node  string `json:"resource.attribute.k8s.node.name"`
			First string `json:"first"`
		}
		if err := dec.Decode(&n); err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("the log store's answer: %w", err)
		}
		nodes = append(nodes, fmt.Sprintf("- %s: %s\n", n.Node, minute(n.First)))
	}
	if len(nodes) == 0 {
		return fmt.Errorf("the log store has no record of ztunnel, so the list would be empty whoever calls")
	}
	slices.Sort(nodes)
	b.WriteString(strings.Join(nodes, ""))
	_, err := io.WriteString(w, b.String())
	return err
}

// minute cuts an RFC 3339 time to the minute, in UTC as the store writes it.
func minute(t string) string {
	if len(t) < 16 {
		return t
	}
	return t[:16] + "Z"
}
