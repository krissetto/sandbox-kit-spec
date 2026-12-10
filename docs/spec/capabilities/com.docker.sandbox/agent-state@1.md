# `com.docker.sandbox/agent-state@1`

Persist one directory or regular file of agent state without replacing
its parent. A Kit can keep sessions, transcripts, and memory in one
runtime-managed store while leaving sibling binaries, settings, and
credentials in the image.

- **Shape**: instance — one entry per cleaned destination path.
- **Permission surface**: yes — the selected state destinations and
  their kinds, separate from volumes and host-shared directories.

## Config

```yaml
capabilities:
  - type: com.docker.sandbox/agent-state@1
    optional: true
    config: {path: /home/agent/.codex/sessions, kind: dir, mode: "0700"}
  - type: com.docker.sandbox/agent-state@1
    optional: true
    config: {path: /home/agent/.codex/history.jsonl, kind: file, mode: "0600"}
```

| Field | Type | Rules |
|---|---|---|
| `path` | string | Required. Absolute sandbox destination. Compare and materialize its slash-cleaned path; NUL and any path that cleans to `/` are invalid. |
| `kind` | string | Required. `dir` (the directory and its contents) or `file` (one regular file). |
| `mode` | string | Optional initial octal permissions (`600`, `0700`, `1777`). Omission or an empty string leaves the initial mode unspecified. |

Additional directories such as `.codex/archived_sessions` and
`.claude/projects` are separate requests. An [optional group](../../SPEC-v3.md#711-capability-groups)
selects a Kit's entries together when partial persistence would be
misleading. The Kit names no host path, volume ID, or backing layout.

## Runtime behavior

- A runtime **MUST** support all selected state entries across the <!-- tck: agent-state@1/single-store -->
  composition with a single backing store. One caller binding suffices;
  a second entry or Kit does not require another volume attachment. The
  store may be a managed volume or a local host-owned directory. The
  key within that store is the cleaned sandbox destination, not the
  path's basename, Kit reference, or declaration order.
- The runtime **MUST NOT** share state between independent sandboxes by <!-- tck: agent-state@1/private-by-default -->
  default. Reusing a store across sandboxes requires an explicit caller
  binding authorized by the runtime. The Kit cannot select that identity.
- With no available or authorized store, the runtime **MUST** skip and <!-- tck: agent-state@1/optional-unavailable -->
  record an optional request without changing the sandbox filesystem;
  it refuses a required request by type during preflight. A runtime
  that requires an explicit binding treats its absence as unavailable.
- The runtime **MUST** expose selected destinations before install or <!-- tck: agent-state@1/exposed-before-hooks -->
  startup hooks and the workload run. The mechanism need not be a mount.
- The runtime **MUST** initialize a missing backing entry as the <!-- tck: agent-state@1/fresh-entries-and-mode -->
  declared kind, seeding it from the corresponding image entry if one
  exists and otherwise starting empty. It applies `mode`, if specified,
  to that newly created entry, not recursively to its children. State
  is usable by the workload user subject to the requested permissions.
- Materializing a destination **MUST NOT** hide or overwrite siblings. <!-- tck: agent-state@1/preserves-siblings -->
  Creating missing parent directories is fine; mounting the whole store
  over `.codex`, for example, can hide the Kit's installed executable.
- The grant **MUST** expose only selected entries, not other contents <!-- tck: agent-state@1/only-declared-exposed -->
  of the backing store, including through a staging mount visible to
  the workload user. Removing a declaration on recreation stops exposing
  its stored entry; it does not erase it. For example, a new
  entry for `/state` does not inherit data retained for `/state/old`
  just because the two destination strings share a prefix.
- State written at a selected path **MUST** survive stop/start, <!-- tck: agent-state@1/rebind-persists -->
  replacement of the sandbox writable layer with the same store, and
  explicit rebinding of that store. This includes any successful file
  replacement. An implementation may refuse a rename over a file mount,
  but cannot report success and silently detach the file from the store.
- Existing backing entries **MUST** retain their contents and permissions <!-- tck: agent-state@1/existing-wins -->
  on attachment. An empty file or directory is existing state, not an
  invitation to copy image defaults again. Changing the requested
  initial mode in a later composition does not chmod stored data.
- Materialization **MUST** stay within the selected sandbox destinations <!-- tck: agent-state@1/confined-paths -->
  and their authorized storage. If a destination or stored entry has an
  incompatible kind, or a link would redirect initialization or exposure
  outside those bounds, refuse rather than replace it or follow it.

Storage provisioning, transport, explicit binding and deletion are
runtime interfaces, not Kit fields. This capability does not prescribe a
cloud API, host directory layout, or concurrent-writer coordination.

## Composition and gate

- Across Kits, requests at the same cleaned path **MUST** merge when <!-- tck: agent-state@1/matching-requests-merge -->
  their kinds and initial modes agree. Compare modes by octal value:
  `600` equals `0600`. Two unspecified modes agree; an unspecified mode
  is distinct from any explicit value, including `000`. A required
  request wins over an optional one. Within one declaration block a
  repeated key is an error, as for other keyed capabilities.
- A composition **MUST** refuse differing kinds or initial modes at the <!-- tck: agent-state@1/no-silent-merge -->
  same cleaned path. There is no precedence between contributors.
- A composition **MUST** refuse one state destination strictly inside <!-- tck: agent-state@1/no-overlap -->
  another and any state destination equal to, above, or below a selected
  [volume](volume@1.md) or [host mount](host-mount@1.md). Compare whole
  path components: `/state/log` and `/state/logs` are disjoint. The
  [engine store](dockerd@1.md#composition) is reserved as well.
- The permission surface **MUST** record each selected kind and cleaned <!-- tck: agent-state@1/separate-permission-surface -->
  path separately from `volume@1` and `host-mount@1`. Adding a path or
  changing its kind requests a new grant; spelling the same path or mode
  differently, or changing the initial mode alone, does not.
