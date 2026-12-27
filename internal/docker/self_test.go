package docker

import (
	"strings"
	"testing"
)

func TestSelfIDFromMountinfo(t *testing.T) {
	id := strings.Repeat("ab", 32)
	other := strings.Repeat("cd", 32)
	tests := []struct {
		name, in, want string
	}{
		{"container", "700 680 8:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw - ext4 /dev/sda1 rw", id},
		{"host", "25 1 8:1 / / rw - ext4 /dev/sda1 rw", ""},
		{"other container's files", "25 1 8:1 /var/lib/docker/containers/" + other + "/hostname /mnt/x rw - ext4 /dev/sda1 rw", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := selfIDFromMountinfo(tt.in); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestLabelsMatchStack(t *testing.T) {
	const wd, pr = "com.docker.compose.project.working_dir", "com.docker.compose.project"
	tests := []struct {
		name     string
		labels   map[string]string
		declared string
		want     bool
	}{
		{"custom project name, same dir", map[string]string{wd: "/r/stacks/stackd", pr: "infra"}, "", true},
		{"custom name, started elsewhere", map[string]string{wd: "/home/me/infra", pr: "infra"}, "infra", true},
		{"started elsewhere, same project", map[string]string{wd: "/home/me/stackd", pr: "stackd"}, "", true},
		{"unrelated", map[string]string{wd: "/r/stacks/plex", pr: "plex"}, "", false},
		{"not compose", nil, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := labelsMatchStack(tt.labels, "/r/stacks/stackd", tt.declared); got != tt.want {
				t.Fatalf("got %v want %v", got, tt.want)
			}
		})
	}
}
