package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgentStateStoreTransportsLiterally(t *testing.T) {
	dir := t.TempDir()
	executable, args := filepath.Join(dir, "adapter"), filepath.Join(dir, "args")
	require.NoError(t, os.WriteFile(executable, []byte("#!/bin/sh\nprintf '%s\\000' \"$@\" > \"$ARGV_FILE\"\nprintf 'sbx-1\\n'\n"), 0700))
	a := New(executable)
	a.Env = []string{"ARGV_FILE=" + args}

	store := "store with spaces 'quotes'"
	_, err := a.Create(t.Context(), []string{"kit-a"}, CreateOptions{AgentStateStore: store})
	require.NoError(t, err)
	raw, err := os.ReadFile(args)
	require.NoError(t, err)
	require.Equal(t, []string{"create", "kit-a", "--agent-state-store", store}, strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"))

	require.NoError(t, a.RemoveAgentStateStore(t.Context(), store))
	raw, err = os.ReadFile(args)
	require.NoError(t, err)
	require.Equal(t, []string{"agent-state-rm", store}, strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"))
}
