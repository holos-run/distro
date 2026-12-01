package rendertest

import (
	"path/filepath"
	"testing"
)

// TestAppSchemaLeavesTheNameToAppRecord checks that no cluster's rendered
// App ResourceGraphDefinition checks the App's name in its schema
// (spec.schema.metadata.validation). The API server checks a kind's schema
// before its admission policies, so a schema check of the name would
// answer a name of the wrong shape or length with the schema's text, and
// app-record's sentences, which the Machines service passes on to the
// person, would never be reached (components/project/app.cue).
func TestAppSchemaLeavesTheNameToAppRecord(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "app-definition", "resourcegraphdefinition-app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no cluster renders the App's ResourceGraphDefinition")
	}
	for _, path := range paths {
		rgd := readYAMLMap(t, path)
		spec, _ := rgd["spec"].(map[string]any)
		schema, _ := spec["schema"].(map[string]any)
		if schema == nil {
			t.Errorf("%s has no spec.schema", path)
			continue
		}
		if meta, ok := schema["metadata"].(map[string]any); ok {
			if v, ok := meta["validation"]; ok {
				t.Errorf("%s checks the App's name in its schema, spec.schema.metadata.validation = %v; leave it to app-record", path, v)
			}
		}
	}
}
