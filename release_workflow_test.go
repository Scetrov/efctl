package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseWorkflowPermissions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repositoryRoot(t), ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if workflow.Permissions == nil || len(workflow.Permissions) != 0 {
		t.Errorf("workflow permissions = %v, want an explicit empty map", workflow.Permissions)
	}
	for job, want := range map[string]map[string]string{
		"build":   {"contents": "read"},
		"release": {"contents": "write", "id-token": "write", "attestations": "write"},
	} {
		got, ok := workflow.Jobs[job]
		if !ok || !reflect.DeepEqual(got.Permissions, want) {
			t.Errorf("job %s permissions = %v, want %v", job, got.Permissions, want)
		}
	}
}
