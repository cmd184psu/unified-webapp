package openaiapi

import "testing"

func TestDenyCommandRefusesLeavingForTheWholeDisk(t *testing.T) {
	for _, cmd := range []string{"cd / && node --test", "cd /Users; ls", "pushd '/' && go test ./...", "true && cd /Volumes/"} {
		if denyCommand(cmd) == "" {
			t.Errorf("%q was allowed", cmd)
		}
	}
	for _, cmd := range []string{"cd static && node --test", "cd ./a/b", "cd .. && go vet ./...", "cd /opt/proj/worktree && go test ./..."} {
		if why := denyCommand(cmd); why != "" {
			t.Errorf("%q was refused: %s", cmd, why)
		}
	}
}
