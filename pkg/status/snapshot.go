package status

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// GatherSnapshotWorld reads the deployment manifest produced by upstream's snapshot.
func GatherSnapshotWorld(workspace string) (WorldInfo, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return WorldInfo{}, fmt.Errorf("open snapshot workspace: %w", err)
	}
	defer root.Close()
	data, err := root.ReadFile(filepath.Join(".efctl", "snapshot", "vendor", "localnet", "world.json"))
	if err != nil {
		return WorldInfo{}, fmt.Errorf("read snapshot manifest: %w", err)
	}
	var manifest struct {
		Packages map[string]struct {
			PublishedAt string `json:"publishedAt"`
		} `json:"packages"`
		SharedObjects map[string]struct {
			ID string `json:"id"`
		} `json:"sharedObjects"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return WorldInfo{}, fmt.Errorf("parse snapshot manifest: %w", err)
	}
	world := WorldInfo{PackageID: manifest.Packages["core"].PublishedAt, Objects: map[string]string{}, Addresses: map[string]string{}}
	for name, object := range manifest.SharedObjects {
		world.Objects[name] = object.ID
	}
	return world, nil
}

// GatherSnapshotContainerStatus reports the upstream snapshot container rather than the legacy playground.
func GatherSnapshotContainerStatus(engine string) []ContainerStat {
	stat := ContainerStat{Name: "frontier-localnet", Status: "Stopped", CPU: "-", Mem: "-"}
	if engine != "" && containerRunning(engine, stat.Name) {
		stat.Status = "Running"
	}
	return []ContainerStat{stat}
}
