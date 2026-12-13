package types

// ScrubTask represents a ZFS pool scrub task.
type ScrubTask struct {
	ID          int      `json:"id"`
	Pool        int      `json:"pool"`
	PoolName    string   `json:"pool_name"`
	Threshold   int      `json:"threshold"`
	Description string   `json:"description"`
	Schedule    Schedule `json:"schedule"`
	Enabled     bool     `json:"enabled"`
}

// ScrubTaskRequest is the body of pool.scrub.create and pool.scrub.update.
type ScrubTaskRequest struct {
	Pool        int      `json:"pool"`
	Threshold   int      `json:"threshold"`
	Description string   `json:"description"`
	Schedule    Schedule `json:"schedule"`
	Enabled     bool     `json:"enabled"`
}
