package db

import (
	"strings"
	"testing"
)

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"sqlite", "sqlite:///data/stackd.db", "sqlite:///data/stackd.db"},
		{"password", "postgres://user:s3cret@host:5432/stackd?sslmode=disable", "postgres://user@host:5432/stackd"},
		{"password in query", "postgres://host/stackd?user=u&password=s3cret", "postgres://host/stackd"},
		{"unparseable", "postgres://user:s3%cret@host/stackd", "[redacted]"},
		{"no host", "postgres:user:s3cret", "[redacted]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactURL(tt.in); got != tt.want {
				t.Fatalf("RedactURL(%q)=%q want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestOpenErrorHidesCredentials(t *testing.T) {
	_, err := Open("host=db user=stackd password=s3cret")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err=%v", err)
	}
}
