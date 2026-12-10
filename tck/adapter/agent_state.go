package adapter

import "context"

// RemoveAgentStateStore removes a suite-owned agent-state@1 backing store
// previously created or bound via CreateOptions.AgentStateStore.
func (a *Adapter) RemoveAgentStateStore(ctx context.Context, store string) error {
	return a.mustRun(ctx, "agent-state-rm", store)
}
