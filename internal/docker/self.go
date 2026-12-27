package docker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/moby/moby/client"
)

// selfMountRe matches the files Docker mounts into every container from the
// container's own state directory. Unlike the hostname, this does not depend on
// the container's configuration.
var selfMountRe = regexp.MustCompile(`/containers/([0-9a-f]{64})/(?:hostname|hosts|resolv\.conf) /etc/`)

func selfIDFromMountinfo(mountinfo string) string {
	if m := selfMountRe.FindStringSubmatch(mountinfo); m != nil {
		return m[1]
	}
	return ""
}

// SelfContainerID returns the ID of the container this process runs in, or ""
// when it does not run in a Docker container.
func SelfContainerID() string {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	return selfIDFromMountinfo(string(data))
}

// ContainerInStack reports whether a container belongs to the compose stack in
// stackDir, by project directory or project name. declaredName is the name set in
// the stack's files, or "" for compose's directory-based default.
func (c *Client) ContainerInStack(ctx context.Context, containerID, stackDir, declaredName string) (bool, error) {
	insp, err := c.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return false, fmt.Errorf("inspect container %s: %w", containerID, err)
	}
	if insp.Container.Config == nil {
		return false, fmt.Errorf("inspect container %s: no config returned", containerID)
	}
	return labelsMatchStack(insp.Container.Config.Labels, stackDir, declaredName), nil
}

func labelsMatchStack(labels map[string]string, stackDir, declaredName string) bool {
	name := declaredName
	if name == "" {
		name = composeProjectName(stackDir)
	}
	workDir, project := labels["com.docker.compose.project.working_dir"], labels["com.docker.compose.project"]
	return (workDir != "" && filepath.Clean(workDir) == filepath.Clean(stackDir)) ||
		(project != "" && project == name)
}
