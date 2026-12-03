package store

import (
	"context"
	"fmt"
	"time"
)

// AgentStats are an agent's proposal and mutation counts over a window,
// counting only what a viewer may see.
type AgentStats struct {
	Proposals           map[string]int // by current status
	MutationsApplied    int
	MedianReviewSeconds *float64 // nil when nothing was reviewed
}

// GetAgentStats counts the proposals the agent created in [since, until)
// by their current status, the median time from creation to review of
// those that were reviewed, and the mutations the agent applied directly
// whose events occurred in the window. Proposals and events the viewer
// may not see are not counted.
func (db *DB) GetAgentStats(ctx context.Context, v Viewer, agentID string, since, until time.Time) (AgentStats, error) {
	s := AgentStats{Proposals: map[string]int{}}
	q := newVisibility(v, agentID, since, until)
	rows, err := db.pool.Query(ctx, `SELECT pr.status, count(*) FROM proposals pr
		WHERE pr.proposer_actor_id = $1 AND pr.created_at >= $2 AND pr.created_at < $3 AND `+q.proposal("pr")+`
		GROUP BY pr.status`, q.args...)
	if err != nil {
		return AgentStats{}, fmt.Errorf("store: agent proposal counts: %w", err)
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return AgentStats{}, fmt.Errorf("store: agent proposal counts: %w", err)
		}
		s.Proposals[status] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return AgentStats{}, fmt.Errorf("store: agent proposal counts: %w", err)
	}

	q = newVisibility(v, agentID, since, until)
	if err := db.pool.QueryRow(ctx, `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM pr.reviewed_at - pr.created_at))
		FROM proposals pr
		WHERE pr.proposer_actor_id = $1 AND pr.created_at >= $2 AND pr.created_at < $3 AND pr.reviewed_at IS NOT NULL
			AND `+q.proposal("pr"), q.args...).Scan(&s.MedianReviewSeconds); err != nil {
		return AgentStats{}, fmt.Errorf("store: agent review time: %w", err)
	}

	q = newVisibility(v, agentID, since, until)
	if err := db.pool.QueryRow(ctx, `SELECT count(DISTINCT e.client_mutation_id) FROM events e
		JOIN mutation_results mr ON mr.client_mutation_id = e.client_mutation_id AND mr.actor_id = $1 AND mr.status = 'applied'
		WHERE e.actor_id = $1 AND e.occurred_at >= $2 AND e.occurred_at < $3 AND `+q.eventVisible("e"), q.args...).Scan(&s.MutationsApplied); err != nil {
		return AgentStats{}, fmt.Errorf("store: agent applied mutations: %w", err)
	}
	return s, nil
}
