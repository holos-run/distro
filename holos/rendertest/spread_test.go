package rendertest

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestTidepoolOneToANode checks that no Deployment on a laptop cluster asks for more
// replicas than it has nodes to run on, where it may run one to a node (a
// required pod anti-affinity on kubernetes.io/hostname) and keeps off the
// control plane (a required node affinity that the control plane's label
// fails): it has one worker. A second replica could run only on the
// control plane before Talos labels it, at bootstrap, and its kubelet refuses
// it the next time the node starts, so after a restart the Deployment is one
// short for good and its Application never Healthy (tidepool.sh up, the
// restart). Cilium's operator was one.
func TestTidepoolOneToANode(t *testing.T) {
	for _, cluster := range laptopClusters {
		t.Run(cluster, func(t *testing.T) { checkOneToANode(t, cluster) })
	}
}

func checkOneToANode(t *testing.T, cluster string) {
	dir := filepath.Join("..", "deploy", "clusters", cluster)
	checked := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o struct {
				Kind     string `yaml:"kind"`
				Metadata struct {
					Name      string `yaml:"name"`
					Namespace string `yaml:"namespace"`
				} `yaml:"metadata"`
				Spec struct {
					Replicas *int `yaml:"replicas"`
					Template struct {
						Spec struct {
							Affinity struct {
								NodeAffinity struct {
									Required struct {
										Terms []struct {
											MatchExpressions []struct {
												Key      string `yaml:"key"`
												Operator string `yaml:"operator"`
											} `yaml:"matchExpressions"`
										} `yaml:"nodeSelectorTerms"`
									} `yaml:"requiredDuringSchedulingIgnoredDuringExecution"`
								} `yaml:"nodeAffinity"`
								PodAntiAffinity struct {
									Required []struct {
										TopologyKey string `yaml:"topologyKey"`
									} `yaml:"requiredDuringSchedulingIgnoredDuringExecution"`
								} `yaml:"podAntiAffinity"`
							} `yaml:"affinity"`
						} `yaml:"spec"`
					} `yaml:"template"`
				} `yaml:"spec"`
			}
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return err
			}
			if o.Kind != "Deployment" {
				continue
			}
			aff := o.Spec.Template.Spec.Affinity
			oneToANode := false
			for _, r := range aff.PodAntiAffinity.Required {
				oneToANode = oneToANode || r.TopologyKey == "kubernetes.io/hostname"
			}
			offControlPlane := len(aff.NodeAffinity.Required.Terms) > 0
			for _, term := range aff.NodeAffinity.Required.Terms {
				fails := false
				for _, e := range term.MatchExpressions {
					fails = fails || (e.Key == controlPlaneRole && e.Operator == "DoesNotExist")
				}
				offControlPlane = offControlPlane && fails
			}
			if !oneToANode || !offControlPlane {
				continue
			}
			checked++
			replicas := 1
			if o.Spec.Replicas != nil {
				replicas = *o.Spec.Replicas
			}
			if replicas > 1 {
				t.Errorf("%s/%s (%s) asks for %d replicas, one to a node and off the control plane, on %s's one worker: set its count to 1 in clusters.cue's %s sizing", o.Metadata.Namespace, o.Metadata.Name, path, replicas, cluster, cluster)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatalf("no Deployment on %s runs one to a node off the control plane; Cilium's operator does", cluster)
	}
}
