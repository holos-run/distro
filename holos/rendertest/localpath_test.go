package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestLocalPathDirIsTheWorkersUserVolume checks that every cluster's
// local-path keeps its volumes in the directory the workers' machine config
// makes for it. The path is written twice, as LocalPathDir in
// components/local-path and as the name of the user volume in
// providers/talos/patches/worker.yaml, which Talos mounts at /var/mnt/<name>
// and shows the kubelet. A path the patch does not make is read-only on the
// node, and local-path's helper pod fails there.
func TestLocalPathDirIsTheWorkersUserVolume(t *testing.T) {
	patch := filepath.Join("..", "..", "providers", "talos", "patches", "worker.yaml")
	data, err := os.ReadFile(patch)
	if err != nil {
		t.Fatal(err)
	}
	var volume struct {
		Kind       string `yaml:"kind"`
		Name       string `yaml:"name"`
		VolumeType string `yaml:"volumeType"`
	}
	if err := yaml.Unmarshal(data, &volume); err != nil {
		t.Fatalf("%s: %v", patch, err)
	}
	if volume.Kind != "UserVolumeConfig" || volume.Name == "" || volume.VolumeType != "directory" {
		t.Fatalf("%s is %+v, want a UserVolumeConfig of type directory", patch, volume)
	}
	want := []string{"/var/mnt/" + volume.Name}

	pattern := filepath.Join("..", "deploy", "clusters", "*", "components", "local-path", "configmap-local-path-config.yaml")
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: %v, %v", pattern, files, err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var configMap struct {
			Data map[string]string `yaml:"data"`
		}
		if err := yaml.Unmarshal(data, &configMap); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var config struct {
			NodePathMap []struct {
				Paths []string `json:"paths"`
			} `json:"nodePathMap"`
		}
		if err := json.Unmarshal([]byte(configMap.Data["config.json"]), &config); err != nil {
			t.Fatalf("%s: config.json: %v", file, err)
		}
		if len(config.NodePathMap) == 0 {
			t.Errorf("%s: config.json has no nodePathMap", file)
		}
		for _, m := range config.NodePathMap {
			if !slices.Equal(m.Paths, want) {
				t.Errorf("%s: paths %v, want %v, the user volume of %s", file, m.Paths, want, patch)
			}
		}
	}
}
