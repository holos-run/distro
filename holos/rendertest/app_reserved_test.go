package rendertest

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestAppReservedNames reads marina's committed render and checks that the
// names an App may not take, the app-admission ConfigMap's data and the
// refused prefixes, cover every name the platform renders there that an App
// would collide with: every namespace an object is in or a Namespace has,
// every claim, and the label under the ingress domain of every hostname an
// HTTPRoute, a Gateway's listener or a ListenerSet's listener answers on.
func TestAppReservedNames(t *testing.T) {
	const domain = "marina.bank.internal"
	refused := regexp.MustCompile(`^(kube|seabank|project)-`)
	cm := findKind(t, committed(t, "app-definition"), "ConfigMap", "app-admission")
	data, _ := cm["data"].(map[string]any)
	if len(data) == 0 {
		t.Fatal("the app-admission ConfigMap has no data")
	}

	missing := map[string]string{}
	need := func(name, why string) {
		if name == "" || refused.MatchString(name) {
			return
		}
		if _, ok := data[name]; !ok {
			missing[name] = why
		}
	}
	for _, dir := range renderedComponents(t) {
		base := filepath.Base(dir)
		if claim, ok := strings.CutPrefix(base, "project-"); ok {
			need(claim, "a claim on marina")
		}
		for _, o := range decodeAll(t, dir) {
			md, _ := o["metadata"].(map[string]any)
			if ns, ok := md["namespace"].(string); ok {
				need(ns, "a namespace of the render")
			}
			spec, _ := o["spec"].(map[string]any)
			var hosts []string
			switch o["kind"] {
			case "Namespace":
				need(md["name"].(string), "a Namespace of the render")
			case "HTTPRoute":
				hs, _ := spec["hostnames"].([]any)
				for _, h := range hs {
					hosts = append(hosts, h.(string))
				}
			case "Gateway", "ListenerSet":
				ls, _ := spec["listeners"].([]any)
				for _, l := range ls {
					if h, ok := l.(map[string]any)["hostname"].(string); ok {
						hosts = append(hosts, h)
					}
				}
			}
			for _, h := range hosts {
				rest, ok := strings.CutSuffix(h, "."+domain)
				if !ok {
					continue
				}
				labels := strings.Split(rest, ".")
				if label := labels[len(labels)-1]; label != "*" {
					need(label, "the host "+h)
				}
			}
		}
	}
	if len(missing) > 0 {
		var lines []string
		for n, why := range missing {
			lines = append(lines, n+" ("+why+")")
		}
		sort.Strings(lines)
		t.Errorf("names an App could take that marina's render uses (add them to Projects.reserved or AppAdmission.reserved):\n%s", strings.Join(lines, "\n"))
	}
}
