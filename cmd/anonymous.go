package cmd

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	dkapi "github.com/apstndb/developerknowledge-go"
	"github.com/spf13/cobra"
)

const noAuthUsage = "send unauthenticated requests, bypassing API keys and ADC (shared IP limits)"

func newReadClient(cmd *cobra.Command) (*apiClient, error) {
	if !cmd.Flags().Changed("no-auth") {
		return newAPIClient(cmd.Context(), authPreferAPIKey)
	}
	anonymous, err := cmd.Flags().GetBool("no-auth")
	if err != nil {
		return nil, err
	}
	if !anonymous {
		return newAPIClient(cmd.Context(), authPreferAPIKey)
	}

	client, err := newAPIClient(cmd.Context(), dkapi.AuthAnonymous)
	if err != nil {
		return nil, err
	}
	if client.verbose {
		fmt.Fprintln(cmd.ErrOrStderr(), "Using --no-auth: ignoring API keys and ADC; IP quota is shared with MCP.")
	}
	client.limiter = &anonymousQuota{minute: 60, day: 1000}
	if cmd.Name() == "search" {
		client.limiter = &anonymousQuota{minute: 10, day: 100}
	}
	return client, nil
}

// One invocation performs either searches or document reads. Record one
// timestamp per token (at most 1,000), including repeated names and retries.
// Other processes and MCP clients sharing the IP are invisible to us.
type anonymousQuota struct {
	minute, day int
	mu          sync.Mutex
	used        []time.Time
}

var _ dkapi.BatchWaiter = (*anonymousQuota)(nil)

func (q *anonymousQuota) Wait(ctx context.Context) error {
	return q.WaitBatch(ctx, 1)
}

func (q *anonymousQuota) WaitBatch(ctx context.Context, n int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		delay, err := q.take(time.Now(), n)
		if err != nil || delay == 0 {
			return err
		}
		if err := dkapi.SleepContext(ctx, delay); err != nil {
			return err
		}
	}
}

// Reserve the entire batch or wait for enough slots. Never sleep through
// a daily limit: the caller can reduce the workload or use credentials.
func (q *anonymousQuota) take(now time.Time, n int) (time.Duration, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n < 1 || n > q.minute {
		return 0, errors.New("invalid anonymous quota weight")
	}
	for len(q.used) > 0 && now.Sub(q.used[0]) >= 24*time.Hour {
		q.used = q.used[1:]
	}
	if len(q.used)+n > q.day {
		return 0, errors.New("anonymous daily quota would be exceeded; try later or use project credentials")
	}
	// The last (minute - n) tokens may still be in the rolling minute.
	// The one immediately preceding them must have expired.
	if i := len(q.used) + n - q.minute - 1; i >= 0 {
		if delay := q.used[i].Add(time.Minute).Sub(now); delay > 0 {
			return delay, nil
		}
	}
	for range n {
		q.used = append(q.used, now)
	}
	return 0, nil
}
