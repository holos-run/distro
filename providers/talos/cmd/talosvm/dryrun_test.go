package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.holos.run/distro/providers/proxmox/preflight"
)

// fakeProxmox is a Proxmox API with the cluster lab's two VMs, which answers
// what talosvm reads and records every request that is not a GET.
type fakeProxmox struct {
	mu      sync.Mutex
	changes []string
	gets    int
}

func (f *fakeProxmox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	reply := func(v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	if r.Method != http.MethodGet {
		f.changes = append(f.changes, r.Method+" "+path)
		reply("UPID:pve-a:1:2:3:x:x:u:")
		return
	}
	f.gets++
	vm := func(vmid int, name, node, tags string) map[string]any {
		return map[string]any{"vmid": vmid, "name": name, "node": node, "type": "qemu", "status": "running", "tags": tags, "maxcpu": 4, "maxmem": 8 << 30}
	}
	switch {
	case path == "/access/permissions":
		privs := map[string]int{}
		for _, p := range preflight.Names(preflight.Required()) {
			privs[p] = 1
		}
		reply(map[string]any{r.URL.Query().Get("path"): privs})
	case path == "/cluster/status":
		reply([]map[string]any{{"type": "cluster", "name": "garage"}})
	case path == "/cluster/resources":
		reply([]map[string]any{
			vm(201, "lab-cp-1", "pve-a", "talosvm;talosvm-cluster-lab;talosvm-role-controlplane"),
			vm(202, "lab-general-1", "pve-b", "talosvm;talosvm-cluster-lab;talosvm-role-worker;talosvm-pool-general"),
		})
	case path == "/nodes/pve-a/qemu/201/config":
		reply(map[string]string{"cores": "4", "memory": "8192", "net0": "virtio=BC:24:11:00:00:01,bridge=k8s", "ipconfig0": "ip=192.0.2.90/32,gw=192.0.2.1"})
	case path == "/nodes/pve-b/qemu/202/config":
		reply(map[string]string{"cores": "4", "memory": "8192", "net0": "virtio=BC:24:11:00:00:02,bridge=k8s", "ipconfig0": "ip=192.0.2.91/32,gw=192.0.2.1"})
	case path == "/nodes/pve-a/qemu/201/pending":
		// The control plane is at the config's size.
		reply([]map[string]any{{"key": "cores", "value": "2"}, {"key": "memory", "value": "8192"}})
	case strings.HasSuffix(path, "/pending"):
		// The worker has half the memory the config gives it.
		reply([]map[string]any{{"key": "cores", "value": "4"}, {"key": "memory", "value": "8192"}})
	default:
		http.NotFound(w, r)
	}
}

// fakeKubectl is a kubectl whose cluster has lab's two nodes, Ready, and no
// pods. It records every call that is not a get.
const fakeKubectl = `#!/bin/sh
node() {
  printf '{"metadata": {"name": "%s"}, "status": {"conditions": [{"type": "Ready", "status": "True"}], "addresses": [{"type": "InternalIP", "address": "%s"}], "nodeInfo": {"bootID": "b"}}}' "$1" "$2"
}
shift
case "$1 $2" in
"get nodes") printf '{"items": ['; node lab-cp-1 192.0.2.90; printf ','; node lab-general-1 192.0.2.91; printf ']}' ;;
"get node") case "$3" in lab-cp-1) node lab-cp-1 192.0.2.90 ;; *) node lab-general-1 192.0.2.91 ;; esac ;;
get\ *) printf '{"items": []}' ;;
*) echo "$*" >>"$KUBECTL_CHANGES" ;;
esac
`

// A dry run changes nothing on Proxmox, through the whole program: restart
// -dry-run in mode power-cycle, and resize -dry-run of VMs that are not at the
// config's size, print the calls they would send and send no POST, PUT or
// DELETE, and kubectl is asked only to get.
func TestDryRunSendsNothing(t *testing.T) {
	root := fakeRepo(t, map[string]string{"lab": `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.90","pools":[{"name":"general","count":1,"cores":4,"memoryMiB":16384,"diskGiB":64}]}`})
	t.Chdir(root)
	api := &fakeProxmox{}
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	kubectl, changes := filepath.Join(dir, "kubectl"), filepath.Join(dir, "kubectl-changes")
	if err := os.WriteFile(kubectl, []byte(fakeKubectl), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECTL_CHANGES", changes)
	getenv := env(map[string]string{"PROXMOX_URL": srv.URL, "PROXMOX_TOKEN_ID": "holos@pve!distro", "PROXMOX_TOKEN_SECRET": "x"})
	common := []string{"-cluster", "lab", "-insecure", "-snippets-dir", dir, "-dry-run"}
	// list with no site network lists the VMs, and says why their addresses
	// are blank.
	var listOut, listErr bytes.Buffer
	noSite := env(map[string]string{"HOLOS_SITE_DIR": "", "PROXMOX_URL": srv.URL, "PROXMOX_TOKEN_ID": "holos@pve!distro", "PROXMOX_TOKEN_SECRET": "x"})
	if err := run(context.Background(), []string{"list", "-cluster", "lab", "-insecure", "-snippets-dir", dir}, &listOut, &listErr, noSite); err != nil {
		t.Fatalf("list: %v\n%s", err, listErr.String())
	}
	if !strings.Contains(listOut.String(), "lab-cp-1") || strings.Count(listErr.String(), "addresses are blank: no site directory with network.json was given") != 1 {
		t.Errorf("list with no site:\n%s%s", listOut.String(), listErr.String())
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"restart -mode power-cycle", append([]string{"restart", "-mode", "power-cycle", "-kubectl", kubectl, "-require-daemonsets", ""}, common...), []string{
			"== lab-general-1 (1/1): worker, vmid 202 on pve-b, Talos at 192.0.2.91\n",
			"power-cycle VM lab-general-1 (vmid 202 on pve-b) through Proxmox\n",
			"# 1/2 shut down lab-general-1 vmid 202 on pve-b\nPOST /api2/json/nodes/pve-b/qemu/202/status/shutdown\n",
			"# 2/2 start lab-general-1 vmid 202 on pve-b\nPOST /api2/json/nodes/pve-b/qemu/202/status/start\n",
			"dry run: sent none of these 2 calls\n",
			"dry run: restarted none of these 1 nodes\n",
		}},
		{"resize", append([]string{"resize"}, common...), []string{
			"PUT /api2/json/nodes/pve-b/qemu/202/config\n",
			"dry run: sent none of these 1 calls\n",
		}},
	} {
		api.gets = 0
		var out, errs bytes.Buffer
		if err := run(context.Background(), tc.args, &out, &errs, getenv); err != nil {
			t.Fatalf("%s: %v\n%s%s", tc.name, err, out.String(), errs.String())
		}
		for _, want := range tc.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: output lacks %q:\n%s", tc.name, want, out.String())
			}
		}
		if len(api.changes) != 0 {
			t.Errorf("%s: sent %v", tc.name, api.changes)
		}
		if api.gets == 0 {
			t.Errorf("%s: read nothing from the API", tc.name)
		}
		if b, _ := os.ReadFile(changes); len(b) != 0 {
			t.Errorf("%s: kubectl ran %s", tc.name, b)
		}
	}
}
