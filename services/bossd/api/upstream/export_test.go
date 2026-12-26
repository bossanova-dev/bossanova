package upstream

import "time"

// ObserveDetached hands a test each detached goroutine's done channel: the
// state poll first, then any callback evaluation, then any re-reads.
func (d *WebhookDispatcher) ObserveDetached(hook func(<-chan struct{})) { d.evalDoneHook = hook }

// StepRechecks replaces the wait before each re-read of an ended PR.
func (d *WebhookDispatcher) StepRechecks(sleep func(time.Duration)) { d.recheckSleep = sleep }
