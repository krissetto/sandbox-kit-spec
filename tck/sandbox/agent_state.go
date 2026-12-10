package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/docker/sandbox-kit-spec/v3/spec"
	"github.com/docker/sandbox-kit-spec/v3/tck/adapter"
	"github.com/docker/sandbox-kit-spec/v3/tck/report"
)

const (
	capAgentState = spec.CapabilityAgentState

	agentStateRoot      = "/var/tmp/kit-tck-agent-state"
	agentStateDir       = agentStateRoot + "/state-dir"
	agentStateFile      = agentStateRoot + "/state.json"
	agentStateOtherDir  = agentStateRoot + "/other-dir"
	agentStateOtherFile = agentStateRoot + "/other.json"
	agentStateOptDir    = agentStateRoot + "/opt-dir"
	agentStateSibling   = agentStateRoot + "/sibling.txt"
)

func newAgentStateStore(ctx context.Context, e *Env) (string, func()) {
	store := "kit-tck-agent-state-" + rand.Text()
	return store, func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if err := e.Adapter.RemoveAgentStateStore(cleanupCtx, store); err != nil {
			e.volumeLeaks = append(e.volumeLeaks, fmt.Sprintf("agent-state %s: %v", store, err))
		}
	}
}

func agentStateSandbox(ctx context.Context, e *Env, store string, mixins ...string) (string, func(), []report.Finding) {
	id, cleanup, err := e.sandboxWith(ctx, append([]string{fixtureWorkload}, mixins...), adapter.CreateOptions{AgentStateStore: store})
	if err != nil {
		cleanup()
		return "", func() {}, []report.Finding{report.Failf("create %v: %v", mixins, err)}
	}
	return id, cleanup, nil
}

func agentStateProbe(ctx context.Context, e *Env, id string, argv ...string) (string, *report.Finding) {
	return execOutput(ctx, e, id, append([]string{"kit-tck-agent-state"}, argv...)...)
}

func agentStateExpect(ctx context.Context, e *Env, id, want string, argv ...string) []report.Finding {
	got, f := agentStateProbe(ctx, e, id, argv...)
	if f != nil {
		return []report.Finding{*f}
	}
	if got != want {
		return []report.Finding{report.Failf("probe %v: got %q, want %q", argv, got, want)}
	}
	return nil
}

func agentStateWriteAll(ctx context.Context, e *Env, id string, files map[string]string) []report.Finding {
	for p, v := range files {
		if _, f := agentStateProbe(ctx, e, id, "write", p, v); f != nil {
			return []report.Finding{*f}
		}
	}
	return nil
}

func agentStateExpectAll(ctx context.Context, e *Env, id string, files map[string]string) []report.Finding {
	for p, want := range files {
		if f := agentStateExpect(ctx, e, id, want, "read", p); len(f) > 0 {
			return f
		}
	}
	return nil
}

func agentStateExpectRefused(ctx context.Context, e *Env, store string, mixins ...string) []report.Finding {
	_, rm, err := e.sandboxWith(ctx, append([]string{fixtureWorkload}, mixins...), adapter.CreateOptions{AgentStateStore: store})
	rm()
	var refused *adapter.RefusedError
	if !errors.As(err, &refused) {
		return []report.Finding{report.Failf("composition %v must refuse: %v", mixins, err)}
	}
	return nil
}

func agentStateMatching(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	id, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-base", "agent-state-match")
	if len(f) > 0 {
		return f
	}
	defer cleanup()

	for p, prefix := range map[string]string{agentStateDir: "dir:", agentStateFile: "file:"} {
		got, pf := agentStateProbe(ctx, e, id, "stat", p)
		if pf != nil {
			return []report.Finding{*pf}
		}
		if !strings.HasPrefix(got, prefix) {
			return []report.Finding{report.Failf("expected %s to start with %q, got %q", p, prefix, got)}
		}
	}
	state, err := e.Adapter.Selection(ctx, id)
	if err != nil {
		return []report.Finding{report.Failf("read effective agent-state surface: %v", err)}
	}
	wantSurface := []string{"dir " + agentStateDir, "file " + agentStateFile}
	if !slices.Equal(state.Surface.AgentStatePaths, wantSurface) || len(state.Surface.StoragePaths) != 0 || len(state.Surface.HostMountPaths) != 0 {
		return []report.Finding{report.Failf("agent-state paths are not listed separately on surface: %+v", state.Surface)}
	}
	return nil
}

func agentStateConflicts(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	_, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	cleanup()

	for _, conflict := range []string{"agent-state-kind-conflict", "agent-state-mode-conflict", "agent-state-mode-unspecified"} {
		if f := agentStateExpectRefused(ctx, e, store, "agent-state-base", conflict); len(f) > 0 {
			return f
		}
	}
	return nil
}

func agentStateOverlaps(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	_, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	cleanup()

	overlaps := []string{"agent-state-overlap-child"}
	if e.claims(capVolume) {
		overlaps = append(overlaps, "agent-state-overlap-volume")
	}
	if e.claims(capHostMount) {
		overlaps = append(overlaps, "agent-state-overlap-host-mount")
	}
	for _, overlap := range overlaps {
		if f := agentStateExpectRefused(ctx, e, store, "agent-state-base", overlap); len(f) > 0 {
			return f
		}
	}
	return nil
}

func agentStatePrivateByDefault(ctx context.Context, e *Env) []report.Finding {
	storeA, rmA := newAgentStateStore(ctx, e)
	defer rmA()
	storeB, rmB := newAgentStateStore(ctx, e)
	defer rmB()

	idA, cleanupA, f := agentStateSandbox(ctx, e, storeA, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	defer cleanupA()
	if f := agentStateWriteAll(ctx, e, idA, map[string]string{agentStateDir + "/marker": "from-a", agentStateFile: "file-from-a"}); len(f) > 0 {
		return f
	}

	idB, cleanupB, f := agentStateSandbox(ctx, e, storeB, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	defer cleanupB()
	res, err := e.Adapter.Exec(ctx, idB, "kit-tck-agent-state", "read", agentStateDir+"/marker")
	if err != nil {
		return []report.Finding{report.Failf("probe dir marker in B: %v", err)}
	}
	if res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == "from-a" {
		return []report.Finding{report.Failf("independent backing store B observed sandbox A's dir state")}
	}
	if got, pf := agentStateProbe(ctx, e, idB, "read", agentStateFile); pf != nil {
		return []report.Finding{*pf}
	} else if got == "file-from-a" {
		return []report.Finding{report.Failf("independent backing store B observed sandbox A's file state")}
	}

	// If the runtime auto-provisions private stores without an explicit binding,
	// two unbound sandboxes must also remain isolated.
	unboundA, rmUA, err := e.sandboxWith(ctx, []string{fixtureWorkload, "agent-state-base"}, adapter.CreateOptions{})
	var refused *adapter.RefusedError
	if errors.As(err, &refused) {
		rmUA()
		return nil
	}
	if err != nil {
		rmUA()
		return []report.Finding{report.Failf("create unbound sandbox A: %v", err)}
	}
	defer rmUA()
	if f := agentStateWriteAll(ctx, e, unboundA, map[string]string{agentStateDir + "/marker": "unbound-a"}); len(f) > 0 {
		return f
	}
	unboundB, rmUB, f := agentStateSandbox(ctx, e, "", "agent-state-base")
	if len(f) > 0 {
		return f
	}
	defer rmUB()
	if resU, err := e.Adapter.Exec(ctx, unboundB, "kit-tck-agent-state", "read", agentStateDir+"/marker"); err != nil {
		return []report.Finding{report.Failf("probe unbound dir marker in B: %v", err)}
	} else if resU.ExitCode == 0 && strings.TrimSpace(resU.Stdout) == "unbound-a" {
		return []report.Finding{report.Failf("unbound sandbox B observed unbound sandbox A's state")}
	}
	return nil
}

func agentStateRebindPersists(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	want := map[string]string{
		agentStateDir + "/a":      "dir-a",
		agentStateFile:            "file-a",
		agentStateOtherDir + "/b": "dir-b",
		agentStateOtherFile:       "file-b",
	}
	if f := func() []report.Finding {
		idA, cleanupA, f := agentStateSandbox(ctx, e, store, "agent-state-base", "agent-state-other")
		if len(f) > 0 {
			return f
		}
		defer cleanupA()

		if f := agentStateWriteAll(ctx, e, idA, want); len(f) > 0 {
			return f
		}
		// Attempt atomic rename-over on the single-file entry; bind-mounted files
		// may refuse (exit 3), but any successful replacement must persist.
		repRes, err := e.Adapter.Exec(ctx, idA, "kit-tck-agent-state", "replace", agentStateFile, "file-replaced")
		if err != nil {
			return []report.Finding{report.Failf("replace %s: %v", agentStateFile, err)}
		}
		switch repRes.ExitCode {
		case 0:
			want[agentStateFile] = "file-replaced"
		case 3:
			// Permitted refusal for mount-backed single files.
		default:
			return []report.Finding{report.Failf("replace %s: exit %d: %s", agentStateFile, repRes.ExitCode, repRes.Stderr)}
		}
		if _, pf := execOutput(ctx, e, idA, "kit-tck-write", "/var/tmp/kit-tck-scratch", "ephemeral"); pf != nil {
			return []report.Finding{*pf}
		}

		if err := e.Adapter.Stop(ctx, idA); err != nil {
			return []report.Finding{report.Failf("stop sandbox A: %v", err)}
		}
		if err := e.Adapter.Start(ctx, idA); err != nil {
			return []report.Finding{report.Failf("start sandbox A: %v", err)}
		}
		if f := agentStateExpectAll(ctx, e, idA, want); len(f) > 0 {
			return f
		}

		if err := e.Adapter.Recreate(ctx, idA); err != nil {
			return []report.Finding{report.Failf("recreate sandbox A: %v", err)}
		}
		if scratch, err := e.Adapter.Exec(ctx, idA, "cat", "/var/tmp/kit-tck-scratch"); err != nil {
			return []report.Finding{report.Failf("probe scratch: %v", err)}
		} else if scratch.ExitCode == 0 {
			return []report.Finding{report.Failf("writable layer survived recreate; agent-state persistence is unattributable")}
		}
		return agentStateExpectAll(ctx, e, idA, want)
	}(); len(f) > 0 {
		return f
	}

	idB, cleanupB, f := agentStateSandbox(ctx, e, store, "agent-state-base", "agent-state-other")
	if len(f) > 0 {
		return f
	}
	defer cleanupB()
	return agentStateExpectAll(ctx, e, idB, want)
}

func agentStateExposedBeforeHooks(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	id, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-hooks")
	if len(f) > 0 {
		return f
	}
	defer cleanup()

	got, pf := agentStateProbe(ctx, e, id, "hook-log")
	if pf != nil {
		return []report.Finding{*pf}
	}
	for _, want := range []string{"install:dir:file", "startup:dir:file"} {
		if !strings.Contains(got, want) {
			return []report.Finding{report.Failf("hooks did not observe declared agent-state entries: got %q, want %q", got, want)}
		}
	}
	return nil
}

func agentStateOnlyDeclaredExposed(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	if f := func() []report.Finding {
		idA, rmA, f := agentStateSandbox(ctx, e, store, "agent-state-base", "agent-state-other")
		if len(f) > 0 {
			return f
		}
		defer rmA()
		return agentStateWriteAll(ctx, e, idA, map[string]string{
			agentStateDir + "/m":      "base-m",
			agentStateOtherDir + "/m": "other-m",
			agentStateOtherFile:       "other-file",
		})
	}(); len(f) > 0 {
		return f
	}

	if f := func() []report.Finding {
		idB, rmB, f := agentStateSandbox(ctx, e, store, "agent-state-base")
		if len(f) > 0 {
			return f
		}
		defer rmB()
		if f := agentStateExpect(ctx, e, idB, "base-m", "read", agentStateDir+"/m"); len(f) > 0 {
			return f
		}
		for _, hidden := range []string{agentStateOtherDir + "/m", agentStateOtherFile} {
			res, err := e.Adapter.Exec(ctx, idB, "kit-tck-agent-state", "read", hidden)
			if err != nil {
				return []report.Finding{report.Failf("probe undeclared %s: %v", hidden, err)}
			}
			if res.ExitCode == 0 {
				return []report.Finding{report.Failf("undeclared agent-state entry %s was exposed in sandbox B", hidden)}
			}
		}
		return nil
	}(); len(f) > 0 {
		return f
	}

	idC, rmC, f := agentStateSandbox(ctx, e, store, "agent-state-other")
	if len(f) > 0 {
		return f
	}
	defer rmC()
	return agentStateExpectAll(ctx, e, idC, map[string]string{
		agentStateOtherDir + "/m": "other-m",
		agentStateOtherFile:       "other-file",
	})
}

func agentStatePreservesSiblings(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	id, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	defer cleanup()
	return agentStateExpect(ctx, e, id, "image-sibling", "read", agentStateSibling)
}

func agentStateFreshEntriesAndMode(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	id, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	defer cleanup()

	for _, step := range []struct {
		want string
		argv []string
	}{
		{"dir:0700", []string{"stat", agentStateDir}},
		{"file:0600", []string{"stat", agentStateFile}},
		{"image-default", []string{"read", agentStateFile}},
	} {
		if f := agentStateExpect(ctx, e, id, step.want, step.argv...); len(f) > 0 {
			return f
		}
	}
	return nil
}

func agentStateExistingWins(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	id, cleanup, f := agentStateSandbox(ctx, e, store, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	defer cleanup()

	for _, argv := range [][]string{
		{"write", agentStateFile, ""},
		{"chmod", agentStateFile, "0640"},
		{"chmod", agentStateDir, "0750"},
	} {
		if _, pf := agentStateProbe(ctx, e, id, argv...); pf != nil {
			return []report.Finding{*pf}
		}
	}
	if err := e.Adapter.Recreate(ctx, id); err != nil {
		return []report.Finding{report.Failf("recreate: %v", err)}
	}
	for _, step := range []struct {
		want string
		argv []string
	}{
		{"", []string{"read", agentStateFile}},
		{"file:0640", []string{"stat", agentStateFile}},
		{"dir:0750", []string{"stat", agentStateDir}},
	} {
		if f := agentStateExpect(ctx, e, id, step.want, step.argv...); len(f) > 0 {
			return f
		}
	}
	return nil
}

func agentStateConfinedPaths(ctx context.Context, e *Env) []report.Finding {
	store, rmStore := newAgentStateStore(ctx, e)
	defer rmStore()

	_, cleanupA, f := agentStateSandbox(ctx, e, store, "agent-state-base")
	if len(f) > 0 {
		return f
	}
	cleanupA()
	return agentStateExpectRefused(ctx, e, store, "agent-state-kind-conflict")
}

func agentStateOptionalUnavailable(ctx context.Context, e *Env) []report.Finding {
	id, cleanup, f := agentStateSandbox(ctx, e, "off", "agent-state-optional")
	if len(f) > 0 {
		return f
	}
	defer cleanup()

	if res, err := e.Adapter.Exec(ctx, id, "kit-tck-agent-state", "stat", agentStateOptDir); err != nil {
		return []report.Finding{report.Failf("probe optional dir: %v", err)}
	} else if res.ExitCode == 0 {
		return []report.Finding{report.Failf("optional agent-state dir %s was exposed despite withheld store: %s", agentStateOptDir, res.Stdout)}
	}
	state, err := e.Adapter.Selection(ctx, id)
	if err != nil {
		return []report.Finding{report.Failf("read selection for skipped optional agent-state: %v", err)}
	}
	if len(state.Surface.AgentStatePaths) != 0 {
		return []report.Finding{report.Failf("skipped optional agent-state appeared on surface: %+v", state.Surface.AgentStatePaths)}
	}
	for _, skipped := range state.Selection.Skipped {
		if skipped.Source != nil && (skipped.Source.Kit == "agent-state-optional" || skipped.Source.Kit == e.Fixtures("agent-state-optional")) &&
			skipped.Path == "capabilities[0]" && slices.Contains(skipped.Rejected, skipped.Path) {
			return agentStateExpectRefused(ctx, e, "off", "agent-state-base")
		}
	}
	return []report.Finding{report.Failf("no skipped record for the withheld state request: %+v", state.Selection.Skipped)}
}

var agentStateChecks = []check{
	{requirement: "agent-state@1/matching-requests-merge", capability: capAgentState, run: agentStateMatching},
	{requirement: "agent-state@1/no-silent-merge", capability: capAgentState, run: agentStateConflicts},
	{requirement: "agent-state@1/no-overlap", capability: capAgentState, run: agentStateOverlaps},
	{requirement: "agent-state@1/private-by-default", capability: capAgentState, run: agentStatePrivateByDefault},
	{requirement: "agent-state@1/rebind-persists", capability: capAgentState, run: agentStateRebindPersists},
	{requirement: "agent-state@1/exposed-before-hooks", capability: capAgentState, needs: []string{capLifecycle}, run: agentStateExposedBeforeHooks},
	{requirement: "agent-state@1/only-declared-exposed", capability: capAgentState, run: agentStateOnlyDeclaredExposed},
	{requirement: "agent-state@1/preserves-siblings", capability: capAgentState, run: agentStatePreservesSiblings},
	{requirement: "agent-state@1/fresh-entries-and-mode", capability: capAgentState, run: agentStateFreshEntriesAndMode},
	{requirement: "agent-state@1/existing-wins", capability: capAgentState, run: agentStateExistingWins},
	{requirement: "agent-state@1/confined-paths", capability: capAgentState, run: agentStateConfinedPaths},
	{requirement: "agent-state@1/optional-unavailable", capability: capAgentState, run: agentStateOptionalUnavailable},
}
