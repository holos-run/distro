package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// staticSitesTrees are the cluster trees the static sites test reads: a
// site's render where RENDERTEST_SITE_RENDER names one, and otherwise the
// committed render, which holds every part but holos-api's own.
func staticSitesTrees(t *testing.T) string {
	t.Helper()
	if os.Getenv(siteRenderVar) != "" {
		return holosAPITrees(t)
	}
	return filepath.Join("..", "deploy", "clusters")
}

// TestHolosAPIStaticSites checks what the platform renders for static sites
// (HolosAPI.staticSites, components/holos-api.cue) on every cluster whose
// ingress Gateway has the listener sites, and that a cluster without it
// renders none of it:
//
//   - the listener is for the sign-in host alone, admits holos-api's routes
//     alone, and has a certificate of that name;
//   - every claim, opted in to the Holos API or not, has a ListenerSet, a
//     Certificate that its own policy approves and an HTTPRoute for
//     *.<claim>.sites.<domain>, to holos-api's sign-in gate, labelled with the
//     claim, by which holos-api finds the projects to check; and an Atespace
//     that holos-api edits;
//   - with a site's render, the server takes the zone and the image, and the
//     Capability is in its namespace where the cluster offers it, says its
//     access outright and names the kind that is limited and counted.
func TestHolosAPIStaticSites(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(staticSitesTrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	strs := func(v any) []string {
		var out []string
		for _, x := range list(v) {
			out = append(out, str(x))
		}
		return out
	}
	meta := func(o map[string]any, k string) string { return str(obj(o["metadata"])[k]) }
	// admits is the one namespace a listener admits routes from.
	admits := func(l map[string]any) string {
		ns := obj(obj(l["allowedRoutes"])["namespaces"])
		ex := list(obj(ns["selector"])["matchExpressions"])
		if str(ns["from"]) != "Selector" || len(ex) != 1 || len(strs(obj(ex[0])["values"])) != 1 {
			return ""
		}
		return strs(obj(ex[0])["values"])[0]
	}
	secret := func(l map[string]any) string {
		refs := list(obj(l["tls"])["certificateRefs"])
		if len(refs) != 1 {
			return ""
		}
		return str(obj(refs[0])["name"])
	}

	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		domain := ""
		certs := map[string][]string{}
		for _, o := range decodeAll(t, filepath.Join(dir, "components", "ingress-gateway")) {
			switch str(o["kind"]) {
			case "Certificate":
				certs[str(obj(o["spec"])["secretName"])] = strs(obj(o["spec"])["dnsNames"])
			case "Gateway":
				for _, l := range list(obj(o["spec"])["listeners"]) {
					l := obj(l)
					if str(l["name"]) != "sites" {
						continue
					}
					host := str(l["hostname"])
					var ok bool
					if domain, ok = strings.CutPrefix(host, "signin."); !ok || !strings.HasPrefix(domain, "sites.") {
						t.Errorf("%s: the listener sites is for %s, want signin.sites.<domain>", cluster, host)
					}
					if admits(l) != "holos-api" {
						t.Errorf("%s: the listener sites admits %v, want holos-api's routes alone", cluster, l["allowedRoutes"])
					}
					defer func() {
						if got := certs[secret(l)]; !slices.Equal(got, []string{host}) {
							t.Errorf("%s: the sign-in host's certificate names %v, want %s", cluster, got, host)
						}
					}()
				}
			}
		}

		claims, err := filepath.Glob(filepath.Join(dir, "components", "project-*"))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, c := range claims {
			name := strings.TrimPrefix(filepath.Base(c), "project-")
			resource, host := "sites-project-"+name, "*."+name+"."+domain
			var set, cert, route, policy, binding, atespace map[string]any
			for _, o := range decodeAll(t, c) {
				switch k, m := str(o["kind"]), meta(o, "name"); {
				case k == "ListenerSet" && m == resource:
					set = o
				case k == "Certificate" && m == resource:
					cert = o
				case k == "HTTPRoute" && m == "sites-"+name:
					route = o
				case k == "CertificateRequestPolicy" && m == resource:
					policy = o
				case k == "ClusterRoleBinding" && m == "approver-policy:"+resource:
					binding = o
				case k == "Atespace" && m == name:
					atespace = o
				}
			}
			if domain == "" {
				if set != nil || cert != nil || route != nil || policy != nil || binding != nil {
					t.Errorf("%s: claim %s renders a part of the static sites' zone, but the cluster has none", cluster, name)
				}
				continue
			}
			if set == nil || cert == nil || route == nil || policy == nil || binding == nil || atespace == nil {
				t.Errorf("%s: claim %s lacks a part of its static sites: ListenerSet %v, Certificate %v, HTTPRoute %v, CertificateRequestPolicy %v, its binding %v, Atespace %v",
					cluster, name, set != nil, cert != nil, route != nil, policy != nil, binding != nil, atespace != nil)
				continue
			}
			n++
			ls := list(obj(set["spec"])["listeners"])
			if len(ls) != 1 || str(obj(ls[0])["hostname"]) != host || admits(obj(ls[0])) != "holos-api" ||
				secret(obj(ls[0])) != str(obj(cert["spec"])["secretName"]) || meta(set, "namespace") != meta(cert, "namespace") {
				t.Errorf("%s: claim %s's listener is %v, want %s with its certificate, for holos-api's routes", cluster, name, ls, host)
			}
			if got := strs(obj(cert["spec"])["dnsNames"]); !slices.Equal(got, []string{host}) {
				t.Errorf("%s: claim %s's certificate names %v, want %s", cluster, name, got, host)
			}
			if got := strs(obj(obj(obj(policy["spec"])["allowed"])["dnsNames"])["values"]); !slices.Equal(got, []string{host}) {
				t.Errorf("%s: claim %s's policy allows %v, want %s", cluster, name, got, host)
			}
			spec := obj(route["spec"])
			parents, rules := list(spec["parentRefs"]), list(spec["rules"])
			if len(parents) != 1 || str(obj(parents[0])["kind"]) != "ListenerSet" || str(obj(parents[0])["name"]) != resource ||
				str(obj(parents[0])["sectionName"]) != str(obj(ls[0])["name"]) || !slices.Equal(strs(spec["hostnames"]), []string{host}) {
				t.Errorf("%s: claim %s's route is on %v for %v", cluster, name, parents, spec["hostnames"])
			}
			if len(rules) != 1 || len(list(obj(rules[0])["backendRefs"])) != 1 ||
				str(obj(list(obj(rules[0])["backendRefs"])[0])["name"]) != "holos-api-actors" || meta(route, "namespace") != "holos-api" {
				t.Errorf("%s: claim %s's route goes to %v, want holos-api-actors", cluster, name, rules)
			}
			if got := str(obj(obj(route["metadata"])["labels"])["api.holos.run/static-sites-project"]); got != name {
				t.Errorf("%s: claim %s's route is labelled for the project %q", cluster, name, got)
			}
			if !slices.Contains(strs(obj(atespace["spec"])["editors"]), "user:system:serviceaccount:holos-api:holos-api") {
				t.Errorf("%s: holos-api is no editor of claim %s's atespace, so it can make no site there", cluster, name)
			}
		}
		if domain == "" {
			continue
		}
		t.Logf("%s: static sites under %s for %d claims", cluster, domain, n)

		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(api); err != nil {
			continue
		}
		var args []string
		signin, offered := false, false
		var capability, crd map[string]any
		for _, o := range decodeAll(t, api) {
			switch str(o["kind"]) {
			case "Deployment":
				for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
					args = append(args, strs(obj(c)["args"])...)
				}
			case "HTTPRoute":
				signin = signin || slices.Contains(strs(obj(o["spec"])["hostnames"]), "signin."+domain)
			case "CustomResourceDefinition":
				if meta(o, "name") == "staticsites.api.holos.run" {
					crd = o
				}
			case "Capability":
				if meta(o, "name") != "static-sites" || meta(o, "namespace") != "holos-api" {
					continue
				}
				offered = true
				spec := obj(o["spec"])
				capability = spec
				res := list(spec["resources"])
				if str(spec["access"]) == "" || spec["enabledByDefault"] == nil || str(spec["displayName"]) == "" ||
					len(res) != 1 || str(obj(res[0])["group"]) != "api.holos.run" || str(obj(res[0])["resource"]) != "staticsites" {
					t.Errorf("%s: the Capability static-sites is %v, want its access, whether it is on by default, a name and the resource staticsites", cluster, spec)
				}
			}
		}
		if !slices.Contains(args, "--serve-sites") || !slices.Contains(args, "--site-domain="+domain) ||
			!slices.ContainsFunc(args, func(a string) bool {
				return strings.HasPrefix(a, "--site-image=") && strings.Contains(a, "/static-site-server:") && strings.Contains(a, "@sha256:")
			}) {
			t.Errorf("%s: the server's flags are %v, want --serve-sites, --site-domain=%s and --site-image by digest", cluster, args, domain)
		}
		if !signin {
			t.Errorf("%s: no route takes signin.%s to holos-api", cluster, domain)
		}
		t.Logf("%s: the capability static-sites is offered: %v", cluster, offered)
		if offered {
			checkViews(t, cluster, capability, crd)
		}
	}
}

// checkViews checks that static sites have a list and a form, and that each
// path in them names a field of the definition of StaticSite of the type the
// console expects there. The API server takes a path that names no field, and
// the console then shows nothing.
func checkViews(t *testing.T, cluster string, spec, crd map[string]any) {
	t.Helper()
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	versions := list(obj(crd["spec"])["versions"])
	if len(versions) != 1 {
		t.Errorf("%s: the definition of StaticSite has %d versions, want 1", cluster, len(versions))
		return
	}
	root := obj(obj(obj(versions[0])["schema"])["openAPIV3Schema"])
	check := func(what, path, kind string) {
		if path == "metadata.name" {
			return
		}
		field := root
		for name := range strings.SplitSeq(path, ".") {
			field = obj(obj(field["properties"])[name])
		}
		got := str(field["type"])
		if str(field["format"]) == "date-time" {
			got = "time"
		}
		if got != kind {
			t.Errorf("%s: %s of static sites names %s, which is of type %q in the definition of StaticSite, want %q", cluster, what, path, got, kind)
		}
	}
	lists, forms := list(spec["lists"]), list(spec["forms"])
	if len(lists) == 0 || len(forms) == 0 {
		t.Errorf("%s: static sites have %d lists and %d forms, want one of each", cluster, len(lists), len(forms))
	}
	for _, l := range lists {
		for _, c := range list(obj(l)["columns"]) {
			c := obj(c)
			check("a column", str(c["path"]), map[string]string{"Text": "string", "Time": "time", "Count": "array"}[str(c["format"])])
			if link := str(c["linkPath"]); link != "" {
				check("a link", link, "string")
			}
		}
	}
	for _, f := range forms {
		for _, d := range list(obj(f)["fields"]) {
			d := obj(d)
			check("an input", str(d["path"]), map[string]string{"Text": "string", "Number": "integer", "YesNo": "boolean", "EmailList": "array"}[str(d["input"])])
		}
	}
}
