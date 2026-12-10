package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgentStateChecksAgainstFake(t *testing.T) {
	rep := runAgainstFake(t, "", agentStateChecks...)
	require.Empty(t, rep.Findings)
}

func TestAgentStateWorkloadProbe(t *testing.T) {
	probe := filepath.Join(FixtureDir, "workload", "kit-tck-agent-state")
	root := t.TempDir()
	logFile := filepath.Join(root, "hooks.log")
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), probe, args...)
		cmd.Env = append(os.Environ(), "KIT_TCK_AGENT_STATE_HOOK_LOG="+logFile)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	dirPath := filepath.Join(root, "state-dir")
	filePath := filepath.Join(root, "state.json")
	require.NoError(t, os.Mkdir(dirPath, 0o700))

	out, err := run("write", filePath, "hello")
	require.NoError(t, err, out)
	out, err = run("read", filePath)
	require.NoError(t, err)
	require.Equal(t, "hello", out)

	out, err = run("chmod", filePath, "0600")
	require.NoError(t, err, out)
	out, err = run("stat", filePath)
	require.NoError(t, err)
	require.Equal(t, "file:0600", out)

	out, err = run("chmod", dirPath, "0750")
	require.NoError(t, err, out)
	out, err = run("stat", dirPath)
	require.NoError(t, err)
	require.Equal(t, "dir:0750", out)

	_, err = run("hook", "install", dirPath, filePath)
	require.NoError(t, err)
	_, err = run("hook", "startup", dirPath, filePath)
	require.NoError(t, err)
	out, err = run("hook-log")
	require.NoError(t, err)
	require.Contains(t, out, "install:dir:file")
	require.Contains(t, out, "startup:dir:file")

	linkPath := filepath.Join(root, "state-link")
	require.NoError(t, os.Symlink(filePath, linkPath))
	out, err = run("stat", linkPath)
	require.NoError(t, err)
	require.Equal(t, "file:0600", out)

	out, err = run("replace", filePath, "replaced")
	require.NoError(t, err, out)
	out, err = run("read", filePath)
	require.NoError(t, err)
	require.Equal(t, "replaced", out)

	_, err = run("stat", filepath.Join(root, "missing"))
	require.Error(t, err)
}
