package spec

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func agentStateCap(path, kind string, mode ...string) Capability {
	cfg := map[string]any{"path": path, "kind": kind}
	if len(mode) > 0 && mode[0] != "" {
		cfg["mode"] = mode[0]
	}
	return Capability{Type: CapabilityAgentState, Config: cfg}
}

func TestAgentStateValidation(t *testing.T) {
	valid := func(caps ...Capability) *Descriptor {
		return &Descriptor{
			SchemaVersion: SchemaVersion,
			Kind:          KindMixin,
			Capabilities:  caps,
		}
	}

	_, err := Validate(valid(
		agentStateCap("/home/agent/.claude", AgentStateDir, "0700"),
		agentStateCap("/home/agent/.claude.json", AgentStateFile, "600"),
		agentStateCap("/home/agent/./notes/", AgentStateDir),
	))
	require.NoError(t, err)

	invalid := []struct {
		name string
		cfg  map[string]any
	}{
		{"relative path", map[string]any{"path": "state", "kind": "dir"}},
		{"root path", map[string]any{"path": "/", "kind": "dir"}},
		{"cleaned root dot", map[string]any{"path": "/.", "kind": "dir"}},
		{"cleaned root dotdot", map[string]any{"path": "/a/..", "kind": "dir"}},
		{"missing kind", map[string]any{"path": "/state"}},
		{"invalid kind", map[string]any{"path": "/state", "kind": "symlink"}},
		{"invalid octal mode", map[string]any{"path": "/state", "kind": "dir", "mode": "0999"}},
		{"null mode", map[string]any{"path": "/state", "kind": "dir", "mode": nil}},
		{"unknown field", map[string]any{"path": "/state", "kind": "dir", "extra": true}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Validate(valid(Capability{Type: CapabilityAgentState, Config: tc.cfg}))
			require.Error(t, err)
		})
	}
}

func TestAgentStatesOf(t *testing.T) {
	states, err := AgentStatesOf([]Capability{
		{Type: CapabilityVolume, Config: map[string]any{"path": "/vol"}},
		agentStateCap("/state/dir", AgentStateDir, "0700"),
		agentStateCap("/state/file", AgentStateFile),
	})
	require.NoError(t, err)
	require.Equal(t, []AgentState{
		{Path: "/state/dir", Kind: AgentStateDir, Mode: "0700"},
		{Path: "/state/file", Kind: AgentStateFile},
	}, states)

	_, err = AgentStatesOf([]Capability{
		{Group: &CapabilityGroup{Capabilities: []Capability{agentStateCap("/state", AgentStateDir)}}},
	})
	require.Error(t, err)
}

func TestSameAgentStateRequest(t *testing.T) {
	cases := []struct {
		name  string
		a, b  AgentState
		match bool
	}{
		{"identical", AgentState{Path: "/state", Kind: "dir", Mode: "0700"}, AgentState{Path: "/state", Kind: "dir", Mode: "0700"}, true},
		{"cleaned path", AgentState{Path: "/state/./dir/", Kind: "dir"}, AgentState{Path: "/state/dir", Kind: "dir"}, true},
		{"octal mode leading zeros", AgentState{Path: "/state", Kind: "file", Mode: "0600"}, AgentState{Path: "/state", Kind: "file", Mode: "600"}, true},
		{"zero modes", AgentState{Path: "/state", Kind: "file", Mode: "0000"}, AgentState{Path: "/state", Kind: "file", Mode: "000"}, true},
		{"empty vs explicit mode", AgentState{Path: "/state", Kind: "dir"}, AgentState{Path: "/state", Kind: "dir", Mode: "0700"}, false},
		{"different mode", AgentState{Path: "/state", Kind: "dir", Mode: "0700"}, AgentState{Path: "/state", Kind: "dir", Mode: "0755"}, false},
		{"different kind", AgentState{Path: "/state", Kind: "dir"}, AgentState{Path: "/state", Kind: "file"}, false},
		{"different path", AgentState{Path: "/state/a", Kind: "dir"}, AgentState{Path: "/state/b", Kind: "dir"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.match, SameAgentStateRequest(tc.a, tc.b))
			require.Equal(t, tc.match, SameAgentStateRequest(tc.b, tc.a))
		})
	}
}

func TestAgentStateInstanceKeyOwnSpace(t *testing.T) {
	stateKey, arity, err := InstanceKeyOf(agentStateCap("/data/./state/", AgentStateDir))
	require.NoError(t, err)
	require.Equal(t, ArityInstance, arity)
	require.Equal(t, InstanceKey{Space: CapabilityAgentState, Parts: []string{"/data/state"}}, stateKey)

	volKey, _, err := InstanceKeyOf(Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/data/state"}})
	require.NoError(t, err)
	require.NotEqual(t, stateKey.Space, volKey.Space)
}

func TestAgentStateSameBlockDuplicatesAndOverlaps(t *testing.T) {
	mixin := func(caps ...Capability) *Descriptor {
		return &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: caps}
	}

	// Duplicate keys (including different spelling) rejected in same block.
	_, err := Validate(mixin(
		agentStateCap("/home/agent/.claude", AgentStateDir),
		agentStateCap("/home/agent/./.claude/", AgentStateDir),
	))
	require.Error(t, err)

	// Sibling paths with shared prefix are allowed.
	_, err = Validate(mixin(
		agentStateCap("/home/agent/.claude", AgentStateDir),
		agentStateCap("/home/agent/.claude.json", AgentStateFile),
		Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/home/agent/.claude-cache"}},
	))
	require.NoError(t, err)

	// Ancestor/descendant overlaps with state or volume/host-mount, and exact state vs volume/host-mount, fail in either order.
	conflicts := []struct {
		name string
		a, b Capability
	}{
		{"state parent vs state child", agentStateCap("/a", AgentStateDir), agentStateCap("/a/b", AgentStateFile)},
		{"state exact vs volume", agentStateCap("/a/b", AgentStateDir), Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/a/./b"}}},
		{"state parent vs volume child", agentStateCap("/a", AgentStateDir), Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/a/b"}}},
		{"state child vs volume parent", agentStateCap("/a/b", AgentStateFile), Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/a"}}},
		{"state exact vs host-mount", agentStateCap("/a/b", AgentStateDir), Capability{Type: CapabilityHostMount, Config: map[string]any{"path": "/a/b"}}},
		{"state parent vs host-mount child", agentStateCap("/a", AgentStateDir), Capability{Type: CapabilityHostMount, Config: map[string]any{"path": "/a/b"}}},
		{"state child vs host-mount parent", agentStateCap("/a/b", AgentStateFile), Capability{Type: CapabilityHostMount, Config: map[string]any{"path": "/a"}}},
		{"volume root vs state", Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/"}}, agentStateCap("/state", AgentStateDir)},
		{"volume cleaned root vs state", Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/a/.."}}, agentStateCap("/state", AgentStateDir)},
	}
	for _, tc := range conflicts {
		t.Run(tc.name+" forward", func(t *testing.T) {
			_, err := Validate(mixin(tc.a, tc.b))
			require.Error(t, err)
		})
		t.Run(tc.name+" reverse", func(t *testing.T) {
			_, err := Validate(mixin(tc.b, tc.a))
			require.Error(t, err)
		})
	}
}

func TestAgentStateDockerdEngineStoreExclusion(t *testing.T) {
	mixin := func(caps ...Capability) *Descriptor {
		return &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: caps}
	}
	dockerd := Capability{Type: CapabilityDockerd}

	for _, p := range []string{"/var/lib/docker", "/var/lib/docker/", "/var/lib/docker/state"} {
		_, err := Validate(mixin(dockerd, agentStateCap(p, AgentStateDir)))
		require.Error(t, err, "expected conflict at %s", p)
	}
	for _, p := range []string{"/var/lib", "/var/lib/docker2", "/var/lib/docker-state"} {
		_, err := Validate(mixin(dockerd, agentStateCap(p, AgentStateDir)))
		require.NoError(t, err, "expected no conflict at %s", p)
	}
}

func TestAgentStateMerge(t *testing.T) {
	contrib := func(ref string, caps ...Capability) Contribution {
		return Contribution{
			Reference:  ref,
			Descriptor: &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: caps},
		}
	}

	// Matching duplicates across contributions merge; stricter optionality wins.
	opt := agentStateCap("/home/agent/.claude", AgentStateDir, "0700")
	opt.Optional = true
	req := agentStateCap("/home/agent/./.claude/", AgentStateDir, "700")
	merged, err := Merge([]Contribution{contrib("a", opt), contrib("b", req)}, MergeOptions{})
	require.NoError(t, err)
	require.Len(t, merged.Descriptor.Capabilities, 1)
	require.False(t, merged.Descriptor.Capabilities[0].Optional)

	// Differing kind or mode fails.
	_, err = Merge([]Contribution{
		contrib("a", agentStateCap("/home/agent/.claude", AgentStateDir, "0700")),
		contrib("b", agentStateCap("/home/agent/.claude", AgentStateFile, "0700")),
	}, MergeOptions{})
	require.Error(t, err)

	_, err = Merge([]Contribution{
		contrib("a", agentStateCap("/home/agent/.claude", AgentStateDir, "0700")),
		contrib("b", agentStateCap("/home/agent/.claude", AgentStateDir, "0755")),
	}, MergeOptions{})
	require.Error(t, err)

	// Overlaps and conflicts fail in either order.
	pairs := [][2]Capability{
		{agentStateCap("/a", AgentStateDir), agentStateCap("/a/b", AgentStateFile)},
		{agentStateCap("/a/b", AgentStateDir), {Type: CapabilityVolume, Config: map[string]any{"path": "/a/b"}}},
		{agentStateCap("/a", AgentStateDir), {Type: CapabilityVolume, Config: map[string]any{"path": "/a/b"}}},
		{agentStateCap("/a/b", AgentStateFile), {Type: CapabilityHostMount, Config: map[string]any{"path": "/a"}}},
		{agentStateCap("/var/lib/docker/state", AgentStateDir), {Type: CapabilityDockerd}},
	}
	for _, pair := range pairs {
		_, err = Merge([]Contribution{contrib("a", pair[0]), contrib("b", pair[1])}, MergeOptions{})
		require.Error(t, err)
		_, err = Merge([]Contribution{contrib("a", pair[1]), contrib("b", pair[0])}, MergeOptions{})
		require.Error(t, err)
	}
}

func TestAgentStateDeferredPublicationAndExpansion(t *testing.T) {
	// Mode arg expansion preserves string spelling rather than coercing to int.
	defMode := "0700"
	d := &Descriptor{
		SchemaVersion: SchemaVersion,
		Kind:          KindMixin,
		Args:          map[string]Arg{"mode": {Description: "state mode", Default: &defMode}},
		Capabilities: []Capability{
			agentStateCap("/state", AgentStateDir, "${{ kit.args.mode }}"),
		},
	}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	expandedRaw, err := ExpandCreateArgs(raw, d.Args, map[string]string{"mode": "700"})
	require.NoError(t, err)
	var expanded Descriptor
	require.NoError(t, json.Unmarshal(expandedRaw, &expanded))
	states, err := AgentStatesOf(expanded.Capabilities)
	require.NoError(t, err)
	require.Equal(t, []AgentState{{Path: "/state", Kind: AgentStateDir, Mode: "700"}}, states)

	// Literal conflicts during deferred publication are refused even when mode is parameterized.
	paramContrib := func(ref string, cap Capability) Contribution {
		return Contribution{
			Reference: ref,
			Descriptor: &Descriptor{
				SchemaVersion: SchemaVersion,
				Kind:          KindMixin,
				Args:          map[string]Arg{"mode": {Description: "mode"}},
				Capabilities:  []Capability{cap},
			},
		}
	}
	plainContrib := func(ref string, cap Capability) Contribution {
		return Contribution{
			Reference: ref,
			Descriptor: &Descriptor{
				SchemaVersion: SchemaVersion,
				Kind:          KindMixin,
				Capabilities:  []Capability{cap},
			},
		}
	}

	paramState := agentStateCap("/a/b", AgentStateDir, "${{ kit.args.mode }}")
	_, err = Merge([]Contribution{
		paramContrib("a", paramState),
		plainContrib("b", agentStateCap("/a", AgentStateDir)),
	}, MergeOptions{})
	require.Error(t, err)

	_, err = Merge([]Contribution{
		paramContrib("a", paramState),
		plainContrib("b", Capability{Type: CapabilityVolume, Config: map[string]any{"path": "/a/b"}}),
	}, MergeOptions{})
	require.Error(t, err)

	_, err = Merge([]Contribution{
		paramContrib("a", agentStateCap("/var/lib/docker/state", AgentStateDir, "${{ kit.args.mode }}")),
		plainContrib("b", Capability{Type: CapabilityDockerd}),
	}, MergeOptions{})
	require.Error(t, err)

	// Literal kind mismatch at the same path cannot be hidden by a parameterized mode.
	_, err = Merge([]Contribution{
		paramContrib("a", agentStateCap("/state", AgentStateDir, "${{ kit.args.mode }}")),
		plainContrib("b", agentStateCap("/state", AgentStateFile)),
	}, MergeOptions{})
	require.Error(t, err)

	// Known mismatched mode (explicit vs explicit, or unspecified vs explicit)
	// at the same path cannot be hidden by a deferred kind.
	_, err = Merge([]Contribution{
		paramContrib("a", agentStateCap("/state", "${{ kit.args.mode }}", "0700")),
		plainContrib("b", agentStateCap("/state", AgentStateDir, "0755")),
	}, MergeOptions{})
	require.Error(t, err)

	_, err = Merge([]Contribution{
		paramContrib("a", agentStateCap("/state", "${{ kit.args.mode }}")),
		plainContrib("b", agentStateCap("/state", AgentStateDir, "0700")),
	}, MergeOptions{})
	require.Error(t, err)

	// kit.env kind vs literal kind is deferred during publication and only
	// rejected if expansion produces a different kind.
	envMerged, err := Merge([]Contribution{
		paramContrib("a", agentStateCap("/state", "${{ kit.env.STATE_KIND }}", "0700")),
		plainContrib("b", agentStateCap("/state", AgentStateDir, "700")),
	}, MergeOptions{})
	require.NoError(t, err)

	// Expanding to a matching kind succeeds when selected and merged.
	dMatch, err := ExpandEnvironment(envMerged.Descriptor, map[string]string{"STATE_KIND": AgentStateDir})
	require.NoError(t, err)
	selMatch, err := SelectCapabilities(t.Context(), "test-kit", dMatch, Supported(CapabilityAgentState))
	require.NoError(t, err)
	_, err = Merge([]Contribution{{Reference: "test-kit", Descriptor: &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: selMatch.Capabilities}}}, MergeOptions{})
	require.NoError(t, err)

	// Expanding to a differing kind is rejected when merged.
	dDiff, err := ExpandEnvironment(envMerged.Descriptor, map[string]string{"STATE_KIND": AgentStateFile})
	require.NoError(t, err)
	selDiff, err := SelectCapabilities(t.Context(), "test-kit", dDiff, Supported(CapabilityAgentState))
	require.NoError(t, err)
	_, err = Merge([]Contribution{{Reference: "test-kit", Descriptor: &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: selDiff.Capabilities}}}, MergeOptions{})
	require.Error(t, err)
}

func TestAgentStateSurfaceAndDiff(t *testing.T) {
	d1 := &Descriptor{
		SchemaVersion: SchemaVersion,
		Kind:          KindMixin,
		Capabilities: []Capability{
			agentStateCap("/home/agent/./.claude/", AgentStateDir, "0700"),
			agentStateCap("/home/agent/.claude.json", AgentStateFile, "0600"),
		},
	}
	s1 := SurfaceOf(d1)
	require.Equal(t, []string{"dir /home/agent/.claude", "file /home/agent/.claude.json"}, s1.AgentStatePaths)

	// Changing mode or path spelling does not widen the surface.
	d2 := &Descriptor{
		SchemaVersion: SchemaVersion,
		Kind:          KindMixin,
		Capabilities: []Capability{
			agentStateCap("/home/agent/.claude", AgentStateDir, "0755"),
			agentStateCap("/home/agent/.claude.json", AgentStateFile),
		},
	}
	require.Empty(t, DiffWidenings(s1, SurfaceOf(d2)))

	// Changing kind from file to dir is a new grant.
	d3 := &Descriptor{
		SchemaVersion: SchemaVersion,
		Kind:          KindMixin,
		Capabilities: []Capability{
			agentStateCap("/home/agent/.claude", AgentStateDir),
			agentStateCap("/home/agent/.claude.json", AgentStateDir),
		},
	}
	diff := DiffWidenings(s1, SurfaceOf(d3))
	require.Len(t, diff, 1)
	require.Equal(t, "agent-state", diff[0].Category)
	require.Equal(t, "dir /home/agent/.claude.json", diff[0].Detail)
}

// A published set retains an optional group's selection boundary: the
// overlapping volume cannot invalidate a group that was never granted.
func TestAgentStateSelectedGroupConflict(t *testing.T) {
	base := &Descriptor{Kind: KindMixin, SchemaVersion: SchemaVersion, Capabilities: []Capability{
		{Type: CapabilityVolume, Config: map[string]any{"path": "/state/archive"}},
		{Group: &CapabilityGroup{Optional: true, Capabilities: []Capability{
			agentStateCap("/state", AgentStateDir), agentStateCap("/history", AgentStateFile),
		}}},
	}}
	published, err := Merge([]Contribution{{Reference: "base", Descriptor: base}}, MergeOptions{})
	require.NoError(t, err)
	for _, accept := range []bool{false, true} {
		types := []string{CapabilityVolume}
		if accept {
			types = append(types, CapabilityAgentState)
		}
		selected, err := SelectCapabilities(t.Context(), "set", published.Descriptor, Supported(types...))
		require.NoError(t, err)
		d := *published.Descriptor
		d.Capabilities = selected.Capabilities
		effective, err := Compose([]Contribution{{Reference: "set", Descriptor: &d}})
		if accept {
			require.ErrorContains(t, err, "/state/archive")
			continue
		}
		require.NoError(t, err)
		require.Len(t, selected.Skipped, 1)
		require.Empty(t, SurfaceOf(effective).AgentStatePaths)
	}
}
