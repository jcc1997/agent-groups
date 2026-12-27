package app

import "sync"

// agentLifecycleMutex returns the per-agent mutex used to serialize explicit
// lifecycle actions (start/stop/restart/continue/reset_session/archive and
// config updates that mutate runtime/session state). It is separate from the
// per-agent delivery lock: lifecycle actions may wait on a slow runtime Spawn
// or Stop without blocking delivery/unread bookkeeping for other agents, and
// nested lifecycle steps inside one action use the *Locked helpers instead of
// re-acquiring this non-reentrant mutex.
func (a *App) agentLifecycleMutex(agentID string) *sync.Mutex {
	a.lifecycleLocksMu.Lock()
	defer a.lifecycleLocksMu.Unlock()
	if a.lifecycleLocks == nil {
		a.lifecycleLocks = map[string]*sync.Mutex{}
	}
	mu := a.lifecycleLocks[agentID]
	if mu == nil {
		mu = &sync.Mutex{}
		a.lifecycleLocks[agentID] = mu
	}
	return mu
}

// lockAgentLifecycle acquires the per-agent lifecycle mutex and returns its
// unlock function. Callers must not call public lifecycle methods that also
// acquire this lock while holding it; call the *Locked internal helpers.
func (a *App) lockAgentLifecycle(agentID string) func() {
	mu := a.agentLifecycleMutex(agentID)
	mu.Lock()
	return mu.Unlock
}
